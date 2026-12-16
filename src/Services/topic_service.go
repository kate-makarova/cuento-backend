package Services

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"database/sql"
	"fmt"
	"strings"
)

func MoveTopics(db *sql.DB, topicIDs []int, targetSubforumID int) error {
	placeholders := strings.Repeat("?,", len(topicIDs)-1) + "?"

	idArgs := make([]interface{}, len(topicIDs))
	for i, id := range topicIDs {
		idArgs[i] = id
	}

	sourceRows, err := db.Query(fmt.Sprintf("SELECT DISTINCT subforum_id FROM topics WHERE id IN (%s)", placeholders), idArgs...)
	var sourceSubforumIDs []int
	if err == nil {
		defer sourceRows.Close()
		for sourceRows.Next() {
			var sfID int
			if sourceRows.Scan(&sfID) == nil {
				sourceSubforumIDs = append(sourceSubforumIDs, sfID)
			}
		}
	}

	moveArgs := make([]interface{}, 0, len(topicIDs)+1)
	moveArgs = append(moveArgs, targetSubforumID)
	moveArgs = append(moveArgs, idArgs...)

	_, err = db.Exec(fmt.Sprintf("UPDATE topics SET subforum_id = ? WHERE id IN (%s)", placeholders), moveArgs...)
	if err != nil {
		return err
	}

	affected := make(map[int]bool)
	affected[targetSubforumID] = true
	for _, id := range sourceSubforumIDs {
		affected[id] = true
	}
	subforumIDs := make([]int, 0, len(affected))
	for id := range affected {
		subforumIDs = append(subforumIDs, id)
	}

	Events.Publish(db, Events.TopicsMoved, Events.TopicsMovedEvent{SubforumIDs: subforumIDs})
	return nil
}

// DeleteTopics soft-deletes the given topics that are not deleted yet (status = DeletedTopic,
// detached from their subforum) and marks the wanted characters of deleted wanted-character
// topics deleted, in one transaction. It then publishes TopicsDeleted (with the counts the forum
// totals lose) and EpisodeTopicsDeleted. Returns the number of topics deleted; topics that were
// already deleted are skipped, so calling it again publishes nothing.
func DeleteTopics(db *sql.DB, topicIDs []int) (int64, error) {
	if len(topicIDs) == 0 {
		return 0, nil
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("starting topic delete transaction: %w", err)
	}
	defer tx.Rollback()

	liveIDs, err := lockLiveTopics(tx, topicIDs)
	if err != nil {
		return 0, err
	}
	if len(liveIDs) == 0 {
		return 0, nil
	}
	event, err := summarizeTopicsToDelete(tx, liveIDs)
	if err != nil {
		return 0, err
	}
	episodeIDs, err := queryInts(tx,
		fmt.Sprintf("SELECT e.id FROM episode_base e JOIN topics t ON t.id = e.topic_id WHERE t.id IN (%s) AND t.type = ?", inPlaceholders(len(liveIDs))),
		append(appendInts(nil, liveIDs), Entities.EpisodeTopic)...)
	if err != nil {
		return 0, fmt.Errorf("loading episodes of topics: %w", err)
	}
	if err := markTopicsDeleted(tx, liveIDs); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing topic delete: %w", err)
	}

	Events.Publish(db, Events.TopicsDeleted, event)
	if len(episodeIDs) > 0 {
		Events.Publish(db, Events.EpisodeTopicsDeleted, Events.EpisodeTopicsDeletedEvent{EpisodeIDs: episodeIDs})
	}
	return int64(len(liveIDs)), nil
}

// lockLiveTopics returns the ids among topicIDs that are not deleted yet, locking their rows.
func lockLiveTopics(tx *sql.Tx, topicIDs []int) ([]int, error) {
	ids, err := queryInts(tx,
		fmt.Sprintf("SELECT id FROM topics WHERE id IN (%s) AND status != ? FOR UPDATE", inPlaceholders(len(topicIDs))),
		append(appendInts(nil, topicIDs), Entities.DeletedTopic)...)
	if err != nil {
		return nil, fmt.Errorf("locking topics to delete: %w", err)
	}
	return ids, nil
}

// summarizeTopicsToDelete builds the TopicsDeleted event for live topics before they are deleted:
// their subforums, their non-deleted posts and the characters whose sheets they are.
func summarizeTopicsToDelete(tx *sql.Tx, topicIDs []int) (Events.TopicsDeletedEvent, error) {
	event := Events.TopicsDeletedEvent{TopicIDs: topicIDs}
	placeholders := inPlaceholders(len(topicIDs))
	var err error

	event.SubforumIDs, err = queryInts(tx,
		fmt.Sprintf("SELECT DISTINCT subforum_id FROM topics WHERE id IN (%s) AND subforum_id IS NOT NULL", placeholders),
		appendInts(nil, topicIDs)...)
	if err != nil {
		return event, fmt.Errorf("loading subforums of topics: %w", err)
	}
	err = tx.QueryRow(
		fmt.Sprintf(`SELECT COUNT(*), COALESCE(SUM(t.type = ?), 0) FROM posts p JOIN topics t ON t.id = p.topic_id
			WHERE t.id IN (%s) AND COALESCE(p.is_deleted, 0) != 1`, placeholders),
		appendInts([]interface{}{Entities.EpisodeTopic}, topicIDs)...,
	).Scan(&event.PostCount, &event.EpisodePostCount)
	if err != nil {
		return event, fmt.Errorf("counting posts of topics: %w", err)
	}
	err = tx.QueryRow(
		fmt.Sprintf(`SELECT COUNT(*), COALESCE(SUM(c.character_status = ?), 0) FROM character_base c JOIN topics t ON t.id = c.topic_id
			WHERE t.id IN (%s) AND t.type = ?`, placeholders),
		append(appendInts([]interface{}{Entities.ActiveCharacter}, topicIDs), Entities.CharacterSheetTopic)...,
	).Scan(&event.CharacterCount, &event.ActiveCharacterCount)
	if err != nil {
		return event, fmt.Errorf("counting characters of topics: %w", err)
	}
	return event, nil
}

// markTopicsDeleted sets the topics to DeletedTopic without a subforum and marks the wanted
// characters of wanted-character topics among them deleted.
func markTopicsDeleted(tx *sql.Tx, topicIDs []int) error {
	placeholders := inPlaceholders(len(topicIDs))
	if _, err := tx.Exec(
		fmt.Sprintf("UPDATE topics SET status = ?, subforum_id = NULL WHERE id IN (%s)", placeholders),
		appendInts([]interface{}{Entities.DeletedTopic}, topicIDs)...); err != nil {
		return fmt.Errorf("deleting topics: %w", err)
	}
	if _, err := tx.Exec(
		fmt.Sprintf("UPDATE wanted_character_base SET is_deleted = 1 WHERE topic_id IN (%s)", placeholders),
		appendInts(nil, topicIDs)...); err != nil {
		return fmt.Errorf("marking wanted characters of topics deleted: %w", err)
	}
	return nil
}

// CanDeleteTopic reports whether userID may delete a topic by authorID in subforumID:
// the author needs subforum_delete_topic (own) or subforum_delete_others_topic, anyone else the latter.
func CanDeleteTopic(userID, authorID, subforumID int, db *sql.DB) bool {
	if userID == 0 {
		return false
	}
	if userID == authorID {
		if ok, err := HasPermission(userID, fmt.Sprintf("subforum_delete_topic:%d", subforumID), db); err == nil && ok {
			return true
		}
	}
	ok, err := HasPermission(userID, fmt.Sprintf("subforum_delete_others_topic:%d", subforumID), db)
	return err == nil && ok
}

func queryInts(db DBExecutor, query string, args ...interface{}) ([]int, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
