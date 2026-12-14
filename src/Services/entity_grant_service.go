package Services

import (
	"database/sql"
	"errors"
	"fmt"
)

var (
	ErrEntityTypeUnknown   = errors.New("unknown entity type")
	ErrEntityNotFound      = errors.New("entity not found")
	ErrEntityGrantInvalid  = errors.New("invalid action for this entity type")
	ErrEntitySubjectType   = errors.New("unknown subject type")
	ErrEntitySubjectAbsent = errors.New("subject not found")
	ErrEntityGrantNotFound = errors.New("grant not found")
)

// maxEntityGrantsListed caps the one-off grants listed for one entity.
const maxEntityGrantsListed = 500

// EntityRef is what permission checks need to know about one entity.
type EntityRef struct {
	Type       string
	ID         int
	OwnerID    int // 0 when the entity has no owner
	SubforumID int // the subforum of a topic-backed entity's topic; 0 otherwise
}

// entityRefQueries select the owner (0 if none) and subforum (0 if none) of one entity by id; no
// row means not found. A character and its profile belong to its player, a wanted character to its
// author, a scene to its topic's author and a mask to its user.
var entityRefQueries = map[string]string{
	EntityChronology: "SELECT created_by, 0 FROM chronologies WHERE id = ?",
	EntityPlaylist:   "SELECT created_by, 0 FROM playlists WHERE id = ?",
	EntityMap:        "SELECT COALESCE(creator_id, 0), 0 FROM interactive_maps WHERE id = ?",
	EntityFaction:    "SELECT 0, 0 FROM factions WHERE id = ?",
	EntityCharacter: `SELECT COALESCE(c.user_id, 0), COALESCE(t.subforum_id, 0)
		FROM character_base c LEFT JOIN topics t ON t.id = c.topic_id WHERE c.id = ?`,
	EntityWantedCharacter: `SELECT w.author_user_id, COALESCE(t.subforum_id, 0)
		FROM wanted_character_base w LEFT JOIN topics t ON t.id = w.topic_id
		WHERE w.id = ? AND COALESCE(w.is_deleted, 0) = 0`,
	EntityEpisode: `SELECT t.author_user_id, COALESCE(t.subforum_id, 0)
		FROM episode_base e JOIN topics t ON t.id = e.topic_id WHERE e.id = ?`,
	EntityCharacterProfile: `SELECT COALESCE(c.user_id, 0), COALESCE(t.subforum_id, 0)
		FROM character_profile_base p JOIN character_base c ON c.id = p.character_id
		LEFT JOIN topics t ON t.id = c.topic_id WHERE p.id = ? AND COALESCE(p.is_mask, 0) = 0`,
	EntityMask: "SELECT COALESCE(user_id, 0), 0 FROM character_profile_base WHERE id = ? AND is_mask = 1",
}

// LoadEntityRef looks up an entity. It returns ErrEntityTypeUnknown or ErrEntityNotFound.
func LoadEntityRef(db *sql.DB, entityType string, id int) (EntityRef, error) {
	query, ok := entityRefQueries[entityType]
	if !ok {
		return EntityRef{}, ErrEntityTypeUnknown
	}
	ref := EntityRef{Type: entityType, ID: id}
	err := db.QueryRow(query, id).Scan(&ref.OwnerID, &ref.SubforumID)
	if errors.Is(err, sql.ErrNoRows) {
		return ref, ErrEntityNotFound
	}
	if err != nil {
		return ref, fmt.Errorf("loading %s %d: %w", entityType, id, err)
	}
	return ref, nil
}

// CanOnEntity loads userID's rights on ref's type and checks one action on it. For a topic-backed
// entity the user must also be able to read its subforum.
func CanOnEntity(db *sql.DB, userID int, ref EntityRef, action string) (bool, error) {
	if readable, err := CanReadEntity(db, userID, ref); err != nil || !readable {
		return false, err
	}
	rights, err := LoadEntityRights(db, userID, ref.Type)
	if err != nil {
		return false, err
	}
	return rights.Can(action, ref.ID, ref.OwnerID), nil
}

// CanReadEntity reports whether userID may read ref's subforum; entities outside subforums are
// readable.
func CanReadEntity(db *sql.DB, userID int, ref EntityRef) (bool, error) {
	if ref.SubforumID == 0 {
		return true, nil
	}
	ok, err := HasPermission(userID, fmt.Sprintf("subforum_read:%d", ref.SubforumID), db)
	if err != nil {
		return false, fmt.Errorf("checking subforum_read:%d: %w", ref.SubforumID, err)
	}
	return ok, nil
}

// EntityGrant is a one-off grant on one entity, as the access panel lists it.
type EntityGrant struct {
	ID          int    `json:"id"`
	SubjectType string `json:"subject_type"`
	SubjectID   int    `json:"subject_id"`
	SubjectName string `json:"subject_name"`
	Action      string `json:"action"`
}

// ListEntityGrants returns the one-off grants on one entity, by subject.
func ListEntityGrants(db *sql.DB, ref EntityRef) ([]EntityGrant, error) {
	rows, err := db.Query(`SELECT ep.id, ep.subject_type, ep.subject_id, ep.action,
			COALESCE(r.name, u.username, cb.name, f.name, '')
		FROM entity_permissions ep
		LEFT JOIN roles r ON ep.subject_type = 'role' AND r.id = ep.subject_id
		LEFT JOIN users u ON ep.subject_type = 'user' AND u.id = ep.subject_id
		LEFT JOIN character_base cb ON ep.subject_type = 'character' AND cb.id = ep.subject_id
		LEFT JOIN factions f ON ep.subject_type = 'faction' AND f.id = ep.subject_id
		WHERE ep.entity_type = ? AND ep.scope = 'one' AND ep.entity_id = ?
		ORDER BY ep.subject_type, ep.subject_id, ep.action
		LIMIT ?`, ref.Type, ref.ID, maxEntityGrantsListed)
	if err != nil {
		return nil, fmt.Errorf("listing grants on %s %d: %w", ref.Type, ref.ID, err)
	}
	defer rows.Close()
	grants := []EntityGrant{}
	for rows.Next() {
		var g EntityGrant
		if err := rows.Scan(&g.ID, &g.SubjectType, &g.SubjectID, &g.Action, &g.SubjectName); err != nil {
			return nil, fmt.Errorf("scanning grants on %s %d: %w", ref.Type, ref.ID, err)
		}
		grants = append(grants, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading grants on %s %d: %w", ref.Type, ref.ID, err)
	}
	return grants, nil
}

// EntityGrantInput is a request to grant one action on one entity to a subject.
type EntityGrantInput struct {
	SubjectType string
	SubjectID   int
	Action      string
}

// ValidateEntityGrant checks a one-off grant against the catalogue. It does not touch the DB.
func ValidateEntityGrant(entityType string, in EntityGrantInput) error {
	def, ok := EntityTypeByName(entityType)
	if !ok {
		return ErrEntityTypeUnknown
	}
	if !entitySubjectTypes[in.SubjectType] {
		return ErrEntitySubjectType
	}
	if in.SubjectID <= 0 {
		return ErrEntitySubjectAbsent
	}
	if !def.ValidScope(in.Action, ScopeOne) {
		return ErrEntityGrantInvalid
	}
	return nil
}

var subjectExistsQueries = map[string]string{
	SubjectRole:      "SELECT EXISTS(SELECT 1 FROM roles WHERE id = ?)",
	SubjectUser:      "SELECT EXISTS(SELECT 1 FROM users WHERE id = ?)",
	SubjectCharacter: "SELECT EXISTS(SELECT 1 FROM character_base WHERE id = ?)",
	SubjectFaction:   "SELECT EXISTS(SELECT 1 FROM factions WHERE id = ?)",
}

// AddEntityGrant grants in.Action on ref to a subject. Granting the same thing twice is a no-op.
func AddEntityGrant(db *sql.DB, ref EntityRef, in EntityGrantInput, grantedBy int) error {
	if err := ValidateEntityGrant(ref.Type, in); err != nil {
		return err
	}
	var exists bool
	if err := db.QueryRow(subjectExistsQueries[in.SubjectType], in.SubjectID).Scan(&exists); err != nil {
		return fmt.Errorf("checking %s %d: %w", in.SubjectType, in.SubjectID, err)
	}
	if !exists {
		return ErrEntitySubjectAbsent
	}
	if _, err := db.Exec(`INSERT IGNORE INTO entity_permissions
		(subject_type, subject_id, entity_type, action, scope, entity_id, created_by)
		VALUES (?, ?, ?, ?, 'one', ?, ?)`,
		in.SubjectType, in.SubjectID, ref.Type, in.Action, ref.ID, grantedBy); err != nil {
		return fmt.Errorf("granting %s on %s %d: %w", in.Action, ref.Type, ref.ID, err)
	}
	return nil
}

// EntityOfGrant returns the entity a one-off grant belongs to, or ErrEntityGrantNotFound.
func EntityOfGrant(db *sql.DB, grantID int) (EntityRef, error) {
	var entityType string
	var entityID int
	err := db.QueryRow("SELECT entity_type, entity_id FROM entity_permissions WHERE id = ? AND scope = 'one'", grantID).
		Scan(&entityType, &entityID)
	if errors.Is(err, sql.ErrNoRows) {
		return EntityRef{}, ErrEntityGrantNotFound
	}
	if err != nil {
		return EntityRef{}, fmt.Errorf("loading grant %d: %w", grantID, err)
	}
	ref, err := LoadEntityRef(db, entityType, entityID)
	if errors.Is(err, ErrEntityNotFound) || errors.Is(err, ErrEntityTypeUnknown) {
		return ref, ErrEntityGrantNotFound
	}
	return ref, err
}

// DeleteEntityGrant removes a one-off grant.
func DeleteEntityGrant(db *sql.DB, grantID int) error {
	if _, err := db.Exec("DELETE FROM entity_permissions WHERE id = ? AND scope = 'one'", grantID); err != nil {
		return fmt.Errorf("deleting grant %d: %w", grantID, err)
	}
	return nil
}

// DeleteEntityGrantsOf removes every one-off grant on an entity; called when it is deleted.
func DeleteEntityGrantsOf(ex dbExecer, entityType string, entityID int) error {
	if _, err := ex.Exec("DELETE FROM entity_permissions WHERE entity_type = ? AND scope = 'one' AND entity_id = ?", entityType, entityID); err != nil {
		return fmt.Errorf("deleting grants on %s %d: %w", entityType, entityID, err)
	}
	return nil
}

// DeleteSubjectGrants removes every grant given to a subject; called when it is deleted.
func DeleteSubjectGrants(ex dbExecer, subjectType string, subjectID int) error {
	if _, err := ex.Exec("DELETE FROM entity_permissions WHERE subject_type = ? AND subject_id = ?", subjectType, subjectID); err != nil {
		return fmt.Errorf("deleting grants of %s %d: %w", subjectType, subjectID, err)
	}
	return nil
}

// DeleteEntityWithGrants deletes one entity with deleteSQL (taking the id) and its one-off
// grants, in one transaction.
func DeleteEntityWithGrants(db *sql.DB, entityType string, id int, deleteSQL string) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting delete of %s %d: %w", entityType, id, err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(deleteSQL, id); err != nil {
		return fmt.Errorf("deleting %s %d: %w", entityType, id, err)
	}
	if err := DeleteEntityGrantsOf(tx, entityType, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing delete of %s %d: %w", entityType, id, err)
	}
	return nil
}

// GrantableRole is a role the access panel offers as a subject.
type GrantableRole struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ListGrantableRoles returns every role, by id.
func ListGrantableRoles(db *sql.DB) ([]GrantableRole, error) {
	rows, err := db.Query("SELECT id, COALESCE(name, '') FROM roles ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("listing roles: %w", err)
	}
	defer rows.Close()
	roles := []GrantableRole{}
	for rows.Next() {
		var r GrantableRole
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, fmt.Errorf("scanning roles: %w", err)
		}
		roles = append(roles, r)
	}
	return roles, rows.Err()
}
