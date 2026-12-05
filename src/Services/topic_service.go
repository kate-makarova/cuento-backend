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

// DeleteTopics soft-deletes topics (status = DeletedTopic, detached from their subforum)
// and publishes TopicsDeleted / EpisodeTopicsDeleted. Returns the number of rows updated.
func DeleteTopics(db *sql.DB, topicIDs []int) (int64, error) {
	if len(topicIDs) == 0 {
		return 0, nil
	}
	placeholders := strings.Repeat("?,", len(topicIDs)-1) + "?"
	idArgs := make([]interface{}, len(topicIDs))
	for i, id := range topicIDs {
		idArgs[i] = id
	}

	subforumIDs, err := queryInts(db,
		fmt.Sprintf("SELECT DISTINCT subforum_id FROM topics WHERE id IN (%s) AND subforum_id IS NOT NULL", placeholders),
		idArgs...)
	if err != nil {
		return 0, fmt.Errorf("loading subforums of topics: %w", err)
	}

	episodeIDs, err := queryInts(db,
		fmt.Sprintf("SELECT e.id FROM episode_base e JOIN topics t ON t.id = e.topic_id WHERE t.id IN (%s) AND t.type = ?", placeholders),
		append(append([]interface{}{}, idArgs...), Entities.EpisodeTopic)...)
	if err != nil {
		return 0, fmt.Errorf("loading episodes of topics: %w", err)
	}

	result, err := db.Exec(
		fmt.Sprintf("UPDATE topics SET status = ?, subforum_id = NULL WHERE id IN (%s)", placeholders),
		append([]interface{}{Entities.DeletedTopic}, idArgs...)...)
	if err != nil {
		return 0, fmt.Errorf("deleting topics: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("counting deleted topics: %w", err)
	}

	if len(subforumIDs) > 0 {
		Events.Publish(db, Events.TopicsDeleted, Events.TopicsDeletedEvent{TopicIDs: topicIDs, SubforumIDs: subforumIDs})
	}
	if len(episodeIDs) > 0 {
		Events.Publish(db, Events.EpisodeTopicsDeleted, Events.EpisodeTopicsDeletedEvent{EpisodeIDs: episodeIDs})
	}
	return deleted, nil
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

func queryInts(db *sql.DB, query string, args ...interface{}) ([]int, error) {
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
