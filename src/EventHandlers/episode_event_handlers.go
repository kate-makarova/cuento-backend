package EventHandlers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"strings"
)

func RegisterEpisodeEventHandlers() {
	// Subscriber 9: Update Global Stats on Episode Created
	Events.Subscribe(Events.EpisodeCreated, func(db *sql.DB, data Events.EventData) {
		_, ok := data.(Events.EpisodeCreatedEvent)
		if !ok {
			return
		}

		_, err := db.Exec("UPDATE global_stats SET stat_value = stat_value + 1 WHERE stat_name = 'total_episode_number'")
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error updating global episode stats: %v", err)
		}

		_, err = db.Exec("UPDATE global_stats SET stat_value = stat_value + 1 WHERE stat_name = 'total_topic_number'")
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error updating global topic stats on episode created: %v", err)
		}
	})

	// Subscriber: Update total_episodes for characters added to a new episode
	Events.Subscribe(Events.EpisodeCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeCreatedEvent)
		if !ok {
			return
		}

		_, err := db.Exec(
			"UPDATE character_base SET total_episodes = total_episodes + 1 WHERE id IN (SELECT character_id FROM episode_character WHERE episode_id = ?)",
			event.EpisodeID,
		)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error updating character total_episodes: %v", err)
		}
	})

	// Subscriber: Decrement total_episodes for characters when episode topics are deleted
	Events.Subscribe(Events.EpisodeTopicsDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeTopicsDeletedEvent)
		if !ok || len(event.EpisodeIDs) == 0 {
			return
		}
		placeholders := strings.Repeat("?,", len(event.EpisodeIDs)-1) + "?"
		args := make([]interface{}, len(event.EpisodeIDs))
		for i, id := range event.EpisodeIDs {
			args[i] = id
		}
		_, err := db.Exec(
			fmt.Sprintf("UPDATE character_base SET total_episodes = GREATEST(total_episodes - 1, 0) WHERE id IN (SELECT character_id FROM episode_character WHERE episode_id IN (%s))", placeholders),
			args...,
		)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error decrementing character total_episodes on episode topic deleted: %v", err)
		}
	})

	// Subscriber: Decrement global total_episode_number when episode topics are deleted
	Events.Subscribe(Events.EpisodeTopicsDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeTopicsDeletedEvent)
		if !ok || len(event.EpisodeIDs) == 0 {
			return
		}
		count := len(event.EpisodeIDs)
		_, err := db.Exec("UPDATE global_stats SET stat_value = GREATEST(stat_value - ?, 0) WHERE stat_name = 'total_episode_number'", count)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error decrementing global total_episode_number on episode topic deleted: %v", err)
		}
	})

	// Subscriber: Update mask_stats total_episodes on episode created
	Events.Subscribe(Events.EpisodeCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeCreatedEvent)
		if !ok {
			return
		}

		rows, err := db.Query(`SELECT DISTINCT cpb.user_id FROM character_profile_base cpb JOIN episode_mask em ON em.mask_id = cpb.id WHERE em.episode_id = ?`, event.EpisodeID)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error fetching mask user IDs on episode created: %v", err)
			return
		}
		defer rows.Close()

		for rows.Next() {
			var uid int
			if rows.Scan(&uid) == nil {
				_, err = db.Exec(`INSERT INTO mask_stats (user_id, total_episodes) VALUES (?, 1) ON DUPLICATE KEY UPDATE total_episodes = total_episodes + 1`, uid)
				if err != nil {
					Logging.Errorf(Services.InstanceOf(db), "Error updating mask_stats total_episodes on episode created: %v", err)
				}
			}
		}
	})

	// Subscriber: Update mask_stats total_episodes on episode updated (diff old vs new mask owners)
	Events.Subscribe(Events.EpisodeUpdated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeUpdatedEvent)
		if !ok {
			return
		}

		prevSet := make(map[int]bool)
		for _, uid := range event.PrevMaskUserIDs {
			prevSet[uid] = true
		}
		newSet := make(map[int]bool)
		for _, uid := range event.NewMaskUserIDs {
			newSet[uid] = true
		}

		for uid := range newSet {
			if !prevSet[uid] {
				_, err := db.Exec(`INSERT INTO mask_stats (user_id, total_episodes) VALUES (?, 1) ON DUPLICATE KEY UPDATE total_episodes = total_episodes + 1`, uid)
				if err != nil {
					Logging.Errorf(Services.InstanceOf(db), "Error incrementing mask_stats total_episodes on episode updated: %v", err)
				}
			}
		}

		for uid := range prevSet {
			if !newSet[uid] {
				_, err := db.Exec(`INSERT INTO mask_stats (user_id, total_episodes) VALUES (?, 0) ON DUPLICATE KEY UPDATE total_episodes = GREATEST(total_episodes - 1, 0)`, uid)
				if err != nil {
					Logging.Errorf(Services.InstanceOf(db), "Error decrementing mask_stats total_episodes on episode updated: %v", err)
				}
			}
		}
	})

	// Subscriber: Update character total_episodes on episode updated (diff old vs new)
	Events.Subscribe(Events.EpisodeUpdated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeUpdatedEvent)
		if !ok {
			return
		}

		prevSet := make(map[int]bool)
		for _, id := range event.PrevCharacterIDs {
			prevSet[id] = true
		}
		newSet := make(map[int]bool)
		for _, id := range event.NewCharacterIDs {
			newSet[id] = true
		}

		for id := range newSet {
			if !prevSet[id] {
				_, err := db.Exec("UPDATE character_base SET total_episodes = total_episodes + 1 WHERE id = ?", id)
				if err != nil {
					Logging.Errorf(Services.InstanceOf(db), "Error incrementing character total_episodes on episode updated: %v", err)
				}
			}
		}

		for id := range prevSet {
			if !newSet[id] {
				_, err := db.Exec("UPDATE character_base SET total_episodes = GREATEST(total_episodes - 1, 0) WHERE id = ?", id)
				if err != nil {
					Logging.Errorf(Services.InstanceOf(db), "Error decrementing character total_episodes on episode updated: %v", err)
				}
			}
		}
	})

	// Subscriber: Notify character owners when a new episode is created with their character
	Events.Subscribe(Events.EpisodeCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeCreatedEvent)
		if !ok {
			return
		}

		rows, err := db.Query(`
			SELECT cb.id, cb.name, cb.user_id
			FROM episode_character ec
			JOIN character_base cb ON ec.character_id = cb.id
			WHERE ec.episode_id = ?`, event.EpisodeID)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error fetching characters for episode created notification: %v", err)
			return
		}
		defer rows.Close()

		for rows.Next() {
			var charID, ownerID int
			var charName string
			if rows.Scan(&charID, &charName, &ownerID) != nil {
				continue
			}
			if ownerID == event.UserID {
				continue
			}
			Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
				UserID:  ownerID,
				Type:    "game",
				Message: fmt.Sprintf("Your character %s was added to a new scene: %s", charName, event.TopicName),
				Data: Entities.NotificationGame{
					TopicId:           int(event.TopicID),
					TopicName:         event.TopicName,
					Type:              "episode_created",
					UserCharacterId:   charID,
					UserCharacterName: charName,
				},
			})
		}
	})

	// Subscriber 10: Update Subforum Stats on Episode Created
	Events.Subscribe(Events.EpisodeCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeCreatedEvent)
		if !ok {
			return
		}

		var username string
		if err := db.QueryRow("SELECT username FROM users WHERE id = ?", event.UserID).Scan(&username); err != nil {
			Services.LogDBError(db, "querying users", err)
		}
		_, err := db.Exec("UPDATE subforums SET topic_number = COALESCE(topic_number, 0) + 1, show_last_topic = true, last_post_topic_id = ?, last_post_topic_name = ?, date_last_post = NOW(), last_post_author_user_name = ? WHERE id = ?", event.TopicID, event.TopicName, username, event.SubforumID)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error updating subforum topic count for episode: %v", err)
		}
	})
}
