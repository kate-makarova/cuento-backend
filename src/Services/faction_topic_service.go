package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	factionTopicPageSize       = 50
	factionTopicCandidateLimit = 10
)

var (
	ErrFactionTopicNotFound  = errors.New("topic not found")
	ErrFactionTopicType      = errors.New("only general and lore topics can be linked to a faction")
	ErrFactionTopicForbidden = errors.New("topic is in a subforum the user cannot read")
)

// CheckFactionVisible returns ErrFactionNotFound when the faction does not exist, or is pending or
// inactive and includeHidden is false.
func CheckFactionVisible(id int, includeHidden bool, db *sql.DB) error {
	var status Entities.FactionStatus
	err := db.QueryRow("SELECT faction_status FROM factions WHERE id = ?", id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && factionHidden(status, includeHidden)) {
		return ErrFactionNotFound
	}
	if err != nil {
		return fmt.Errorf("loading faction %d: %w", id, err)
	}
	return nil
}

// ListFactionTopics returns one page of the topics linked to a faction, by name, leaving out
// deleted topics and topics in subforums the viewer cannot read.
func ListFactionTopics(factionID, viewerID, page int, db *sql.DB) ([]Entities.FactionTopic, bool, error) {
	if page < 1 {
		page = 1
	}
	readable, err := GetVisibleSubforums(viewerID, "subforum_read", db)
	if err != nil {
		return nil, false, fmt.Errorf("loading readable subforums: %w", err)
	}
	if len(readable) == 0 {
		return []Entities.FactionTopic{}, false, nil
	}
	args := []interface{}{factionID, Entities.DeletedTopic}
	args = appendInts(args, readable)
	args = append(args, factionTopicPageSize+1, (page-1)*factionTopicPageSize)
	items, err := queryFactionTopics(db, `
		SELECT t.id, t.name, t.type, t.subforum_id, s.name
		FROM faction_topics ft
		JOIN topics t ON t.id = ft.topic_id
		JOIN subforums s ON s.id = t.subforum_id
		WHERE ft.faction_id = ? AND t.status != ? AND t.subforum_id IN (`+inPlaceholders(len(readable))+`)
		ORDER BY t.name, t.id
		LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, false, fmt.Errorf("listing topics of faction %d: %w", factionID, err)
	}
	hasMore := len(items) > factionTopicPageSize
	if hasMore {
		items = items[:factionTopicPageSize]
	}
	return items, hasMore, nil
}

// SearchFactionTopicCandidates returns general and lore topics whose name contains term, that the
// user can read and that are not linked to the faction yet.
func SearchFactionTopicCandidates(factionID, userID int, term string, db *sql.DB) ([]Entities.FactionTopic, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return []Entities.FactionTopic{}, nil
	}
	readable, err := GetVisibleSubforums(userID, "subforum_read", db)
	if err != nil {
		return nil, fmt.Errorf("loading readable subforums: %w", err)
	}
	if len(readable) == 0 {
		return []Entities.FactionTopic{}, nil
	}
	args := []interface{}{Entities.GeneralTopic, Entities.LoreTopic, Entities.DeletedTopic, "%" + term + "%"}
	args = appendInts(args, readable)
	args = append(args, factionID, factionTopicCandidateLimit)
	items, err := queryFactionTopics(db, `
		SELECT t.id, t.name, t.type, t.subforum_id, s.name
		FROM topics t
		JOIN subforums s ON s.id = t.subforum_id
		WHERE t.type IN (?, ?) AND t.status != ? AND t.name LIKE ?
		  AND t.subforum_id IN (`+inPlaceholders(len(readable))+`)
		  AND NOT EXISTS (SELECT 1 FROM faction_topics ft WHERE ft.faction_id = ? AND ft.topic_id = t.id)
		ORDER BY t.name, t.id
		LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("searching topics for faction %d: %w", factionID, err)
	}
	return items, nil
}

// LinkFactionTopic links a general or lore topic the user can read to a faction. Linking a topic
// that is already linked changes nothing.
func LinkFactionTopic(factionID int, topicID int64, userID int, db *sql.DB) error {
	var topicType Entities.TopicType
	var status Entities.TopicStatus
	var subforumID int
	err := db.QueryRow("SELECT type, status, subforum_id FROM topics WHERE id = ?", topicID).Scan(&topicType, &status, &subforumID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status == Entities.DeletedTopic) {
		return ErrFactionTopicNotFound
	}
	if err != nil {
		return fmt.Errorf("loading topic %d: %w", topicID, err)
	}
	if topicType != Entities.GeneralTopic && topicType != Entities.LoreTopic {
		return ErrFactionTopicType
	}
	canRead, err := HasPermission(userID, fmt.Sprintf("subforum_read:%d", subforumID), db)
	if err != nil {
		return fmt.Errorf("checking read access to subforum %d: %w", subforumID, err)
	}
	if !canRead {
		return ErrFactionTopicForbidden
	}
	if _, err := db.Exec("INSERT IGNORE INTO faction_topics (faction_id, topic_id) VALUES (?, ?)", factionID, topicID); err != nil {
		return fmt.Errorf("linking topic %d to faction %d: %w", topicID, factionID, err)
	}
	return nil
}

// UnlinkFactionTopic removes a topic from a faction. Removing a link that does not exist changes
// nothing.
func UnlinkFactionTopic(factionID int, topicID int64, db *sql.DB) error {
	if _, err := db.Exec("DELETE FROM faction_topics WHERE faction_id = ? AND topic_id = ?", factionID, topicID); err != nil {
		return fmt.Errorf("unlinking topic %d from faction %d: %w", topicID, factionID, err)
	}
	return nil
}

func queryFactionTopics(db *sql.DB, query string, args ...interface{}) ([]Entities.FactionTopic, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Entities.FactionTopic{}
	for rows.Next() {
		var it Entities.FactionTopic
		if err := rows.Scan(&it.Id, &it.Name, &it.Type, &it.SubforumId, &it.SubforumName); err != nil {
			return nil, fmt.Errorf("scanning topic: %w", err)
		}
		items = append(items, it)
	}
	return items, rows.Err()
}
