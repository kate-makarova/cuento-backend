package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"fmt"
	"strings"
)

// EntityRights holds every entity permission one user has on one entity type, loaded in a few
// queries so that any number of entities can be checked without more.
type EntityRights struct {
	userID int
	all    map[string]bool
	own    map[string]bool
	one    map[string]map[int]bool
}

// Can reports whether the user may perform action on the entity entityID owned by ownerID.
// Type-level actions (create) pass 0 for both.
func (r EntityRights) Can(action string, entityID, ownerID int) bool {
	if r.all[action] {
		return true
	}
	if r.own[action] && r.userID != 0 && ownerID == r.userID {
		return true
	}
	return entityID != 0 && r.one[action][entityID]
}

// Flags returns the edit, delete and manage-access flags of one entity for the UI.
func (r EntityRights) Flags(entityID, ownerID int) Entities.EntityAccessFlags {
	return Entities.EntityAccessFlags{
		CanEdit:         r.Can(ActionEdit, entityID, ownerID),
		CanDelete:       r.Can(ActionDelete, entityID, ownerID),
		CanManageAccess: r.Can(ActionManageAccess, entityID, ownerID),
	}
}

// CanAll reports whether the user may perform action on every entity of the type.
func (r EntityRights) CanAll(action string) bool {
	return r.all[action]
}

// CanSome reports whether the user may perform action on any entity at all: all of them, their
// own ones or at least one granted to them.
func (r EntityRights) CanSome(action string) bool {
	return r.all[action] || (r.userID != 0 && r.own[action]) || len(r.one[action]) > 0
}

// entitySubjects are the subjects whose grants reach one user.
type entitySubjects struct {
	roleIDs      []int
	characterIDs []int
	factionIDs   []int
}

// LoadEntityRights loads userID's rights on entityType. Users without a role count as guests,
// and guest grants reach everyone (as in HasPermission). Character grants reach the owner of an
// active character; faction grants reach the owners of active characters in that faction or
// any of its sub-factions.
func LoadEntityRights(db *sql.DB, userID int, entityType string) (EntityRights, error) {
	subjects, err := loadEntitySubjects(db, userID)
	if err != nil {
		return EntityRights{}, err
	}

	where := []string{"(subject_type = 'role' AND subject_id IN (" + inPlaceholders(len(subjects.roleIDs)) + "))"}
	args := []interface{}{entityType}
	args = appendInts(args, subjects.roleIDs)
	if userID != 0 {
		where = append(where, "(subject_type = 'user' AND subject_id = ?)")
		args = append(args, userID)
	}
	if len(subjects.characterIDs) > 0 {
		where = append(where, "(subject_type = 'character' AND subject_id IN ("+inPlaceholders(len(subjects.characterIDs))+"))")
		args = appendInts(args, subjects.characterIDs)
	}
	if len(subjects.factionIDs) > 0 {
		where = append(where, "(subject_type = 'faction' AND subject_id IN ("+inPlaceholders(len(subjects.factionIDs))+"))")
		args = appendInts(args, subjects.factionIDs)
	}

	rows, err := db.Query(`SELECT action, scope, entity_id FROM entity_permissions
		WHERE entity_type = ? AND (`+strings.Join(where, " OR ")+`)`, args...)
	if err != nil {
		return EntityRights{}, fmt.Errorf("loading %s rights of user %d: %w", entityType, userID, err)
	}
	defer rows.Close()
	var grants []EntityRightGrant
	for rows.Next() {
		var g EntityRightGrant
		if err := rows.Scan(&g.Action, &g.Scope, &g.EntityID); err != nil {
			return EntityRights{}, fmt.Errorf("scanning %s rights of user %d: %w", entityType, userID, err)
		}
		grants = append(grants, g)
	}
	if err := rows.Err(); err != nil {
		return EntityRights{}, fmt.Errorf("reading %s rights of user %d: %w", entityType, userID, err)
	}
	return BuildEntityRights(userID, grants), nil
}

// EntityRightGrant is one grant reaching a user, as LoadEntityRights reads it.
type EntityRightGrant struct {
	Action   string
	Scope    string
	EntityID int
}

// BuildEntityRights combines the grants reaching userID on one entity type.
func BuildEntityRights(userID int, grants []EntityRightGrant) EntityRights {
	r := EntityRights{userID: userID, all: map[string]bool{}, own: map[string]bool{}, one: map[string]map[int]bool{}}
	for _, g := range grants {
		r.add(g.Action, g.Scope, g.EntityID)
	}
	return r
}

func (r EntityRights) add(action, scope string, entityID int) {
	switch scope {
	case ScopeAll:
		r.all[action] = true
	case ScopeOwn:
		r.own[action] = true
	case ScopeOne:
		if r.one[action] == nil {
			r.one[action] = map[int]bool{}
		}
		r.one[action][entityID] = true
	}
}

func appendInts(args []interface{}, ids []int) []interface{} {
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}

func loadEntitySubjects(db *sql.DB, userID int) (entitySubjects, error) {
	var s entitySubjects
	var err error
	if s.roleIDs, err = loadSubjectRoles(db, userID); err != nil {
		return s, err
	}
	if userID == 0 {
		return s, nil
	}
	memberFactions, err := loadActiveCharacters(db, userID, &s)
	if err != nil {
		return s, err
	}
	if len(memberFactions) > 0 {
		if s.factionIDs, err = withAncestorFactions(db, memberFactions); err != nil {
			return s, err
		}
	}
	return s, nil
}

// loadSubjectRoles returns the user's roles plus the guest role.
func loadSubjectRoles(db *sql.DB, userID int) ([]int, error) {
	rows, err := db.Query(`SELECT role_id FROM user_role WHERE user_id = ?
		UNION SELECT id FROM roles WHERE name = 'guest'`, userID)
	if err != nil {
		return nil, fmt.Errorf("loading roles of user %d: %w", userID, err)
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning roles of user %d: %w", userID, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading roles of user %d: %w", userID, err)
	}
	if len(ids) == 0 {
		ids = []int{0} // keeps the IN list valid; no role has id 0
	}
	return ids, nil
}

// loadActiveCharacters fills s.characterIDs with the user's active characters and returns the
// factions they belong to.
func loadActiveCharacters(db *sql.DB, userID int, s *entitySubjects) ([]int, error) {
	rows, err := db.Query(`SELECT cb.id, cf.faction_id FROM character_base cb
		LEFT JOIN character_faction cf ON cf.character_id = cb.id
		WHERE cb.user_id = ? AND cb.character_status = 0`, userID)
	if err != nil {
		return nil, fmt.Errorf("loading active characters of user %d: %w", userID, err)
	}
	defer rows.Close()
	seenCharacter := map[int]bool{}
	var factions []int
	for rows.Next() {
		var characterID int
		var factionID sql.NullInt64
		if err := rows.Scan(&characterID, &factionID); err != nil {
			return nil, fmt.Errorf("scanning active characters of user %d: %w", userID, err)
		}
		if !seenCharacter[characterID] {
			seenCharacter[characterID] = true
			s.characterIDs = append(s.characterIDs, characterID)
		}
		if factionID.Valid {
			factions = append(factions, int(factionID.Int64))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading active characters of user %d: %w", userID, err)
	}
	return factions, nil
}

// withAncestorFactions returns factionIDs plus every faction above them in the tree.
func withAncestorFactions(db *sql.DB, factionIDs []int) ([]int, error) {
	rows, err := db.Query("SELECT id, parent_id FROM factions")
	if err != nil {
		return nil, fmt.Errorf("loading faction tree: %w", err)
	}
	defer rows.Close()
	parent := map[int]int{}
	for rows.Next() {
		var id int
		var parentID sql.NullInt64
		if err := rows.Scan(&id, &parentID); err != nil {
			return nil, fmt.Errorf("scanning faction tree: %w", err)
		}
		if parentID.Valid {
			parent[id] = int(parentID.Int64)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading faction tree: %w", err)
	}
	return FactionsWithAncestors(factionIDs, parent), nil
}

// FactionsWithAncestors walks up parent links from each faction. A cycle stops the walk.
func FactionsWithAncestors(factionIDs []int, parent map[int]int) []int {
	seen := map[int]bool{}
	var out []int
	for _, id := range factionIDs {
		for id != 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
			id = parent[id]
		}
	}
	return out
}
