package EventHandlers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func refreshSubforumStats(db *sql.DB, subforumID int) {
	var topicCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM topics WHERE subforum_id = ? AND status != ?", subforumID, Entities.DeletedTopic).Scan(&topicCount); err != nil {
		Services.LogDBError(db, "querying topics", err)
	}

	var postCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM posts p JOIN topics t ON p.topic_id = t.id WHERE t.subforum_id = ? AND COALESCE(p.is_deleted, 0) != 1 AND t.status != ?", subforumID, Entities.DeletedTopic).Scan(&postCount); err != nil {
		Services.LogDBError(db, "querying posts", err)
	}

	var lastPostID *int64
	var lastPostTopicID *int64
	var lastPostTopicName *string
	var lastPostDate *time.Time
	var lastPostAuthor *string

	err := db.QueryRow(`
		SELECT p.id, t.id, t.name, p.date_created, u.username
		FROM posts p
		JOIN topics t ON p.topic_id = t.id
		LEFT JOIN users u ON u.id = p.author_user_id
		WHERE t.subforum_id = ? AND COALESCE(p.is_deleted, 0) != 1 AND t.status != ?
		ORDER BY p.date_created DESC
		LIMIT 1
	`, subforumID, Entities.DeletedTopic).Scan(&lastPostID, &lastPostTopicID, &lastPostTopicName, &lastPostDate, &lastPostAuthor)

	if err == sql.ErrNoRows {
		var lastTopicID *int64
		var lastTopicName *string
		err2 := db.QueryRow("SELECT id, name FROM topics WHERE subforum_id = ? AND status != ? ORDER BY date_created DESC LIMIT 1", subforumID, Entities.DeletedTopic).Scan(&lastTopicID, &lastTopicName)
		if err2 == sql.ErrNoRows {
			if _, err := db.Exec(`UPDATE subforums SET topic_number = 0, post_number = 0,
				last_post_topic_id = NULL, last_post_topic_name = NULL,
				last_post_id = NULL, date_last_post = NULL,
				last_post_author_user_name = NULL, show_last_topic = NULL
				WHERE id = ?`, subforumID); err != nil {
				Services.LogDBError(db, "updating subforums", err)
			}
		} else if err2 == nil {
			if _, err := db.Exec(`UPDATE subforums SET topic_number = ?, post_number = ?,
				last_post_topic_id = ?, last_post_topic_name = ?,
				last_post_id = NULL, date_last_post = NULL,
				last_post_author_user_name = NULL, show_last_topic = true
				WHERE id = ?`, topicCount, postCount, lastTopicID, lastTopicName, subforumID); err != nil {
				Services.LogDBError(db, "updating subforums", err)
			}
		}
	} else if err == nil {
		if _, err := db.Exec(`UPDATE subforums SET topic_number = ?, post_number = ?,
			last_post_topic_id = ?, last_post_topic_name = ?,
			last_post_id = ?, date_last_post = ?,
			last_post_author_user_name = ?, show_last_topic = false
			WHERE id = ?`,
			topicCount, postCount, lastPostTopicID, lastPostTopicName,
			lastPostID, lastPostDate, lastPostAuthor, subforumID); err != nil {
			Services.LogDBError(db, "updating subforums", err)
		}
	}
}

// MarkTopicPostsDeleted sets is_deleted on every post of the given topics, so queries that
// filter posts only by is_deleted also skip posts of deleted topics. Only topics still in
// DeletedTopic status are touched; returns the number of posts marked.
func MarkTopicPostsDeleted(db *sql.DB, topicIDs []int) (int64, error) {
	if len(topicIDs) == 0 {
		return 0, nil
	}
	placeholders := strings.Repeat("?,", len(topicIDs)-1) + "?"
	args := make([]interface{}, 0, len(topicIDs)+1)
	args = append(args, Entities.DeletedTopic)
	for _, id := range topicIDs {
		args = append(args, id)
	}
	result, err := db.Exec(fmt.Sprintf(`
		UPDATE posts p
		JOIN topics t ON t.id = p.topic_id
		SET p.is_deleted = 1
		WHERE t.status = ? AND t.id IN (%s) AND COALESCE(p.is_deleted, 0) != 1`, placeholders), args...)
	if err != nil {
		return 0, fmt.Errorf("marking posts of topics %v deleted: %w", topicIDs, err)
	}
	return result.RowsAffected()
}

// CountDeletedTopics lowers the forum totals by what the deleted topics held (never below 0).
func CountDeletedTopics(db *sql.DB, event Events.TopicsDeletedEvent) error {
	_, err := db.Exec(`
		UPDATE global_stats SET stat_value = GREATEST(stat_value - CASE stat_name
			WHEN 'total_topic_number' THEN ?
			WHEN 'total_post_number' THEN ?
			WHEN 'total_episode_post_number' THEN ?
			WHEN 'total_character_number' THEN ?
			WHEN 'total_active_character_number' THEN ?
		END, 0)
		WHERE stat_name IN ('total_topic_number', 'total_post_number', 'total_episode_post_number', 'total_character_number', 'total_active_character_number')`,
		len(event.TopicIDs), event.PostCount, event.EpisodePostCount, event.CharacterCount, event.ActiveCharacterCount)
	if err != nil {
		return fmt.Errorf("lowering forum totals for deleted topics %v: %w", event.TopicIDs, err)
	}
	return nil
}

func RegisterTopicEventHandlers() {
	// Subscriber: Lower the forum totals by the deleted topics
	Events.Subscribe(Events.TopicsDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicsDeletedEvent)
		if !ok {
			return
		}
		if err := CountDeletedTopics(db, event); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error counting deleted topics: %v", err)
		}
	})

	// Subscriber: Soft-delete the posts of deleted topics
	Events.Subscribe(Events.TopicsDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicsDeletedEvent)
		if !ok {
			return
		}
		if _, err := MarkTopicPostsDeleted(db, event.TopicIDs); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error soft-deleting posts of deleted topics: %v", err)
		}
	})

	// Subscriber: Count the new topic. Its opening post is counted by the PostCreated handlers.
	Events.Subscribe(Events.TopicCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicCreatedEvent)
		if !ok {
			return
		}
		if err := CountCreatedTopic(db, event); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error counting created topic %d: %v", event.TopicID, err)
			return
		}
		Events.Publish(db, Events.SubforumUpdated, Events.SubforumUpdatedEvent{SubforumID: event.SubforumID})
	})

	// Subscriber 3: Refresh subforum stats when topics are moved
	Events.Subscribe(Events.TopicsMoved, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicsMovedEvent)
		if !ok {
			return
		}
		for _, id := range event.SubforumIDs {
			refreshSubforumStats(db, id)
			Events.Publish(db, Events.SubforumUpdated, Events.SubforumUpdatedEvent{SubforumID: id})
		}
	})

	// Subscriber 3b: Refresh subforum stats when topics are deleted
	Events.Subscribe(Events.TopicsDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicsDeletedEvent)
		if !ok {
			return
		}
		for _, id := range event.SubforumIDs {
			refreshSubforumStats(db, id)
			Events.Publish(db, Events.SubforumUpdated, Events.SubforumUpdatedEvent{SubforumID: id})
		}
	})

	// Subscriber: Notify page_changed on subforum updated
	Events.Subscribe(Events.SubforumUpdated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.SubforumUpdatedEvent)
		if !ok {
			return
		}

		sfIDStr := strconv.Itoa(event.SubforumID)

		viewforumUserIDs := Services.SiteFor(db).Hub.GetUserIDsOnPage("viewforum", sfIDStr)
		if len(viewforumUserIDs) > 0 {
			Services.SiteFor(db).Hub.BroadcastToUsers(viewforumUserIDs, map[string]interface{}{
				"type": "page_changed",
				"data": Entities.NotificationPageChanged{PageType: "viewforum", Id: &sfIDStr},
			})
		}

		indexUserIDs := Services.SiteFor(db).Hub.GetUserIDsOnPageType("index")
		for _, uid := range indexUserIDs {
			sfID := event.SubforumID
			noHighlight := false
			var h bool
			if uid != 0 {
				if err := db.QueryRow(
					"SELECT hide_new_posts_index FROM user_subforum_settings WHERE user_id = ? AND subforum_id = ?",
					uid, event.SubforumID,
				).Scan(&h); err != nil {
					Services.LogDBError(db, "querying user_subforum_settings", err)
				}
				noHighlight = h
			}
			Services.SiteFor(db).Hub.SendNotification(uid, map[string]interface{}{
				"type": "page_changed",
				"data": Entities.NotificationPageChanged{
					PageType:    "index",
					SubforumID:  &sfID,
					NoHighlight: noHighlight,
				},
			})
		}
	})

	// Subscriber 4: Notify Topic Viewers
	Events.Subscribe(Events.UserReadingTopic, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.UserReadingTopicEvent)
		if !ok {
			return
		}

		// Get all users currently reading this topic
		users := Services.SiteFor(db).Activity.GetUsersOnPage("topic", event.TopicID)

		// Construct the notification message — only visible users appear in the list
		viewerList := make([]Entities.ShortUser, 0, len(users))
		for _, u := range users {
			if u.IsVisible {
				viewerList = append(viewerList, Entities.ShortUser{Id: u.UserID, Username: u.Username})
			}
		}

		// topic_id lets the client ignore a list meant for a topic it has already left
		topicID, _ := strconv.Atoi(event.TopicID)
		notification := map[string]interface{}{
			"type":     "topic_viewers_update",
			"topic_id": topicID,
			"data":     viewerList,
		}

		// Send to each user on the page
		for _, u := range users {
			Services.SiteFor(db).Hub.SendNotification(u.UserID, notification)
		}
	})

	// Subscriber: Broadcast topic_full to users currently viewing the topic
	Events.Subscribe(Events.TopicFull, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicFullEvent)
		if !ok {
			return
		}
		pageID := strconv.FormatInt(event.TopicID, 10)
		userIDs := Services.SiteFor(db).Hub.GetUserIDsOnPage("topic", pageID)
		if len(userIDs) == 0 {
			return
		}
		Services.SiteFor(db).Hub.BroadcastToUsers(userIDs, map[string]interface{}{
			"type":                   "topic_full",
			"topic_id":               event.TopicID,
			"triggered_by_user_id":   event.TriggeredByUser,
			"triggered_by_post_date": event.TriggeredByPostDate,
		})
	})
}

// CountCreatedTopic adds the topic to the forum and subforum topic counts. Post counts are left to
// the opening post's PostCreated event, so the post is counted once.
func CountCreatedTopic(db *sql.DB, event Events.TopicCreatedEvent) error {
	if _, err := db.Exec("UPDATE global_stats SET stat_value = stat_value + 1 WHERE stat_name = 'total_topic_number'"); err != nil {
		return fmt.Errorf("updating global topic count: %w", err)
	}
	if _, err := db.Exec("UPDATE subforums SET topic_number = COALESCE(topic_number, 0) + 1 WHERE id = ?", event.SubforumID); err != nil {
		return fmt.Errorf("updating topic count of subforum %d: %w", event.SubforumID, err)
	}
	return nil
}
