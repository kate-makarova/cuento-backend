package Services

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"database/sql"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
)

var (
	ErrAssociationNotFound   = errors.New("association not found")
	ErrAssociationTargetType = errors.New("unknown association target type")
	ErrAssociationTarget     = errors.New("association target not found")
	ErrAssociationExists     = errors.New("the playlist is already attached or was declined")
	ErrAssociationNotPending = errors.New("the association is not waiting for approval")
	ErrPlaylistForbidden     = errors.New("not allowed to change this playlist or association")
	ErrAssociationNoApprover = errors.New("nobody can approve a playlist for this target")
	associationTargetColumns = map[string]string{
		Entities.PlaylistTargetCharacter:       "character_id",
		Entities.PlaylistTargetWantedCharacter: "wanted_character_id",
		Entities.PlaylistTargetEpisode:         "episode_id",
	}
)

// AssociationTarget is a character, wanted character or episode a playlist can be attached to.
// OwnerID is who approves proposals: the character's player, the wanted character's author or
// the episode's creator (0 when there is nobody). TopicID/SubforumID locate its topic, if any.
type AssociationTarget struct {
	Type       string
	Id         int
	Name       string
	OwnerID    int
	TopicID    *int
	SubforumID *int
}

// AssociationStatusFor decides whether a new association is approved at once: when the target's
// owner attaches it, or a player of the episode does. Everyone else proposes it.
func AssociationStatusFor(attacherID, ownerID int, isEpisodePlayer bool) string {
	if (ownerID != 0 && attacherID == ownerID) || isEpisodePlayer {
		return Entities.AssociationApproved
	}
	return Entities.AssociationPending
}

// LoadAssociationTarget loads a target by type and id. Targets whose topic is deleted, and
// deleted wanted characters, count as not found.
func LoadAssociationTarget(entityType string, id int, db *sql.DB) (AssociationTarget, error) {
	var query string
	switch entityType {
	case Entities.PlaylistTargetCharacter:
		query = `SELECT x.name, x.user_id, x.topic_id, t.subforum_id FROM character_base x
			LEFT JOIN topics t ON t.id = x.topic_id WHERE x.id = ? AND (t.id IS NULL OR t.status <> ?)`
	case Entities.PlaylistTargetWantedCharacter:
		query = `SELECT x.name, x.author_user_id, x.topic_id, t.subforum_id FROM wanted_character_base x
			LEFT JOIN topics t ON t.id = x.topic_id WHERE x.id = ? AND (t.id IS NULL OR t.status <> ?) AND COALESCE(x.is_deleted, FALSE) = FALSE`
	case Entities.PlaylistTargetEpisode:
		query = `SELECT x.name, t.author_user_id, x.topic_id, t.subforum_id FROM episode_base x
			LEFT JOIN topics t ON t.id = x.topic_id WHERE x.id = ? AND (t.id IS NULL OR t.status <> ?)`
	default:
		return AssociationTarget{}, ErrAssociationTargetType
	}
	target := AssociationTarget{Type: entityType, Id: id}
	var name sql.NullString
	var owner, topic, subforum sql.NullInt64
	err := db.QueryRow(query, id, Entities.DeletedTopic).Scan(&name, &owner, &topic, &subforum)
	if errors.Is(err, sql.ErrNoRows) {
		return target, ErrAssociationTarget
	}
	if err != nil {
		return target, fmt.Errorf("loading %s %d: %w", entityType, id, err)
	}
	target.Name = name.String
	target.OwnerID = int(owner.Int64)
	if topic.Valid {
		v := int(topic.Int64)
		target.TopicID = &v
	}
	if subforum.Valid {
		v := int(subforum.Int64)
		target.SubforumID = &v
	}
	return target, nil
}

// CanReadAssociationTarget reports whether the user may read the target's topic subforum.
func CanReadAssociationTarget(userID int, target AssociationTarget, db *sql.DB) (bool, error) {
	if target.SubforumID == nil {
		return true, nil
	}
	return HasPermission(userID, fmt.Sprintf("subforum_read:%d", *target.SubforumID), db)
}

func isEpisodePlayer(episodeID, userID int, db *sql.DB) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM episode_character ec JOIN character_base cb ON cb.id = ec.character_id
		WHERE ec.episode_id = ? AND cb.user_id = ?`, episodeID, userID).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("checking players of episode %d: %w", episodeID, err)
	}
	return n > 0, nil
}

// AttachPlaylist attaches a playlist to a target on behalf of userID and returns the new
// association's id and status. Side effects: notifies the target's owner of a proposal, or the
// other players of an episode when the playlist is added to it at once.
func AttachPlaylist(playlistID int, target AssociationTarget, userID int, db *sql.DB) (int, string, error) {
	player := false
	if target.Type == Entities.PlaylistTargetEpisode {
		var err error
		if player, err = isEpisodePlayer(target.Id, userID, db); err != nil {
			return 0, "", err
		}
	}
	status := AssociationStatusFor(userID, target.OwnerID, player)
	if status == Entities.AssociationPending && target.OwnerID == 0 {
		return 0, "", ErrAssociationNoApprover
	}
	// An association approved at once counts as reviewed by the user who attached it.
	query := fmt.Sprintf(`INSERT INTO playlist_associations (playlist_id, %s, status, proposed_by, reviewed_by, reviewed_at)
		VALUES (?, ?, ?, ?, ?, CASE WHEN ? IS NULL THEN NULL ELSE NOW() END)`, associationTargetColumns[target.Type])
	var reviewedBy interface{}
	if status == Entities.AssociationApproved {
		reviewedBy = userID
	}
	res, err := db.Exec(query, playlistID, target.Id, status, userID, reviewedBy, reviewedBy)
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		return 0, "", ErrAssociationExists
	}
	if err != nil {
		return 0, "", fmt.Errorf("inserting association: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, "", fmt.Errorf("reading association id: %w", err)
	}
	if err := notifyAssociation(int(id), playlistID, target, userID, status, db); err != nil {
		return 0, "", err
	}
	return int(id), status, nil
}

// storedAssociation is an association row with what deciding on it needs.
type storedAssociation struct {
	Id            int
	PlaylistId    int
	PlaylistName  string
	PlaylistOwner int
	Status        string
	Target        AssociationTarget
}

// loadStoredAssociation loads an association for userID to act on. An association whose target
// the user may not read is forbidden.
func loadStoredAssociation(id, userID int, db *sql.DB) (storedAssociation, error) {
	a := storedAssociation{Id: id}
	var characterID, wantedID, episodeID sql.NullInt64
	err := db.QueryRow(`SELECT pa.playlist_id, p.name, p.created_by, pa.status, pa.character_id, pa.wanted_character_id, pa.episode_id
		FROM playlist_associations pa JOIN playlists p ON p.id = pa.playlist_id WHERE pa.id = ?`, id).
		Scan(&a.PlaylistId, &a.PlaylistName, &a.PlaylistOwner, &a.Status, &characterID, &wantedID, &episodeID)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrAssociationNotFound
	}
	if err != nil {
		return a, fmt.Errorf("loading association %d: %w", id, err)
	}
	entityType, entityID := associationTargetOf(characterID, wantedID, episodeID)
	a.Target, err = LoadAssociationTarget(entityType, entityID, db)
	if errors.Is(err, ErrAssociationTarget) {
		return a, ErrAssociationNotFound
	}
	if err != nil {
		return a, err
	}
	canRead, err := CanReadAssociationTarget(userID, a.Target, db)
	if err != nil {
		return a, err
	}
	if !canRead {
		return a, ErrPlaylistForbidden
	}
	return a, nil
}

func associationTargetOf(characterID, wantedID, episodeID sql.NullInt64) (string, int) {
	switch {
	case characterID.Valid:
		return Entities.PlaylistTargetCharacter, int(characterID.Int64)
	case wantedID.Valid:
		return Entities.PlaylistTargetWantedCharacter, int(wantedID.Int64)
	default:
		return Entities.PlaylistTargetEpisode, int(episodeID.Int64)
	}
}

// ReviewPlaylistAssociation approves or declines a pending association. Only the target's owner
// may do it. Side effect: approving one for an episode notifies the episode's other players.
func ReviewPlaylistAssociation(id, userID int, approve bool, db *sql.DB) error {
	a, err := loadStoredAssociation(id, userID, db)
	if err != nil {
		return err
	}
	if userID == 0 || userID != a.Target.OwnerID {
		return ErrPlaylistForbidden
	}
	if a.Status != Entities.AssociationPending {
		return ErrAssociationNotPending
	}
	status := Entities.AssociationDeclined
	if approve {
		status = Entities.AssociationApproved
	}
	if _, err := db.Exec("UPDATE playlist_associations SET status = ?, reviewed_by = ?, reviewed_at = NOW() WHERE id = ?", status, userID, id); err != nil {
		return fmt.Errorf("reviewing association %d: %w", id, err)
	}
	if !approve {
		return nil
	}
	return notifyAssociation(id, a.PlaylistId, a.Target, userID, status, db)
}

// RemovePlaylistAssociation detaches a playlist. Whoever can edit the playlist may remove an
// approved or pending association; the target's owner may remove any. A declined one stays for
// the playlist side, so the same playlist cannot be proposed again.
func RemovePlaylistAssociation(id, userID int, db *sql.DB) error {
	a, err := loadStoredAssociation(id, userID, db)
	if err != nil {
		return err
	}
	rights, err := LoadEntityRights(db, userID, EntityPlaylist)
	if err != nil {
		return err
	}
	isTargetOwner := userID != 0 && userID == a.Target.OwnerID
	if !isTargetOwner && (!rights.Can(ActionEdit, a.PlaylistId, a.PlaylistOwner) || a.Status == Entities.AssociationDeclined) {
		return ErrPlaylistForbidden
	}
	if _, err := db.Exec("DELETE FROM playlist_associations WHERE id = ?", id); err != nil {
		return fmt.Errorf("deleting association %d: %w", id, err)
	}
	return nil
}

// associationSelect reads associations with their playlist and target names; queryAssociations
// scans it.
const associationSelect = `SELECT pa.id, pa.playlist_id, p.name, p.created_by, pu.username, pa.character_id, pa.wanted_character_id, pa.episode_id,
	COALESCE(cb.name, wc.name, eb.name, ''), COALESCE(wc.topic_id, eb.topic_id), pa.status, prop.username
	FROM playlist_associations pa
	JOIN playlists p ON p.id = pa.playlist_id
	JOIN users pu ON pu.id = p.created_by
	JOIN users prop ON prop.id = pa.proposed_by
	LEFT JOIN character_base cb ON cb.id = pa.character_id
	LEFT JOIN wanted_character_base wc ON wc.id = pa.wanted_character_id
	LEFT JOIN episode_base eb ON eb.id = pa.episode_id`

type associationRow struct {
	Entities.PlaylistAssociation
	playlistOwnerID int
}

func queryAssociations(query string, args []interface{}, db *sql.DB) ([]associationRow, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("loading associations: %w", err)
	}
	defer rows.Close()
	result := []associationRow{}
	for rows.Next() {
		var r associationRow
		var characterID, wantedID, episodeID, topicID sql.NullInt64
		var proposer string
		if err := rows.Scan(&r.Id, &r.PlaylistId, &r.PlaylistName, &r.playlistOwnerID, &r.PlaylistOwner, &characterID, &wantedID, &episodeID,
			&r.EntityName, &topicID, &r.Status, &proposer); err != nil {
			return nil, fmt.Errorf("scanning association: %w", err)
		}
		r.EntityType, r.EntityId = associationTargetOf(characterID, wantedID, episodeID)
		if topicID.Valid {
			v := int(topicID.Int64)
			r.TopicId = &v
		}
		r.ProposedBy = &proposer
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("loading associations: %w", err)
	}
	return result, nil
}

// ListTargetAssociations returns the playlists attached to a target that the user may see:
// approved ones when seeAssociations is set, and pending ones only for the target's owner.
func ListTargetAssociations(target AssociationTarget, userID int, seeAssociations bool, db *sql.DB) (approved, pending []Entities.PlaylistAssociation, err error) {
	approved, pending = []Entities.PlaylistAssociation{}, []Entities.PlaylistAssociation{}
	isOwner := userID != 0 && userID == target.OwnerID
	if !seeAssociations && !isOwner {
		return approved, pending, nil
	}
	rights, err := LoadEntityRights(db, userID, EntityPlaylist)
	if err != nil {
		return nil, nil, err
	}
	query := associationSelect + " WHERE pa." + associationTargetColumns[target.Type] + " = ? AND pa.status IN (?, ?) ORDER BY pa.id"
	rows, err := queryAssociations(query, []interface{}{target.Id, Entities.AssociationApproved, Entities.AssociationPending}, db)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		switch {
		case r.Status == Entities.AssociationApproved && seeAssociations:
			r.CanRemove = isOwner || rights.Can(ActionEdit, r.PlaylistId, r.playlistOwnerID)
			approved = append(approved, r.PlaylistAssociation)
		case r.Status == Entities.AssociationPending && isOwner:
			pending = append(pending, r.PlaylistAssociation)
		}
	}
	return approved, pending, nil
}

// notifyAssociation tells the right people about a new association: the target's owner of a
// proposal, or the other players of an episode that a playlist was added to it.
func notifyAssociation(associationID, playlistID int, target AssociationTarget, actorID int, status string, db *sql.DB) error {
	if status == Entities.AssociationApproved && target.Type != Entities.PlaylistTargetEpisode {
		return nil
	}
	var playlistName, actorName string
	if err := db.QueryRow("SELECT p.name, u.username FROM playlists p JOIN users u ON u.id = ? WHERE p.id = ?", actorID, playlistID).
		Scan(&playlistName, &actorName); err != nil {
		return fmt.Errorf("loading names for association %d: %w", associationID, err)
	}
	data := Entities.NotificationPlaylist{
		AssociationId: associationID,
		PlaylistId:    playlistID,
		PlaylistName:  playlistName,
		EntityType:    target.Type,
		EntityId:      target.Id,
		EntityName:    target.Name,
		TopicId:       target.TopicID,
		UserId:        actorID,
		UserName:      actorName,
	}
	templateData := map[string]interface{}{"User": actorName, "Playlist": playlistName, "Entity": target.Name}

	if status == Entities.AssociationPending {
		message := TData(NewLocalizer(db, GetUserLanguage(target.OwnerID, db)), "playlist.notification.proposal", templateData)
		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID: target.OwnerID, Type: "playlist_proposal", Message: message, Data: data,
		})
		return nil
	}

	rows, err := db.Query(`SELECT DISTINCT u.id, COALESCE(u.interface_language, '')
		FROM episode_character ec
		JOIN character_base cb ON cb.id = ec.character_id
		JOIN users u ON u.id = cb.user_id
		WHERE ec.episode_id = ? AND u.id <> ?`, target.Id, actorID)
	if err != nil {
		return fmt.Errorf("loading players of episode %d: %w", target.Id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var recipientID int
		var lang string
		if err := rows.Scan(&recipientID, &lang); err != nil {
			return fmt.Errorf("scanning episode player: %w", err)
		}
		if lang == "" {
			lang = "en"
		}
		message := TData(NewLocalizer(db, lang), "playlist.notification.added", templateData)
		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID: recipientID, Type: "playlist_added", Message: message, Data: data,
		})
	}
	return rows.Err()
}
