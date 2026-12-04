package EventHandlers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Features"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
)

func RegisterCharacterEventHandlers() {
	// Subscriber 7: Update Global Stats on Character Created
	Events.Subscribe(Events.CharacterCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterCreatedEvent)
		if !ok {
			return
		}

		if _, err := db.Exec("UPDATE global_stats SET stat_value = stat_value + 1 WHERE stat_name = 'total_character_number'"); err != nil {
			fmt.Printf("Error updating total_character_number on create: %v\n", err)
		}
		if _, err := db.Exec("UPDATE global_stats SET stat_value = stat_value + 1 WHERE stat_name = 'total_topic_number'"); err != nil {
			fmt.Printf("Error updating global topic stats on character created: %v\n", err)
		}

		var username string
		_ = db.QueryRow("SELECT username FROM users WHERE id = ?", event.AuthorUserID).Scan(&username)
		if _, err := db.Exec("UPDATE subforums SET topic_number = COALESCE(topic_number, 0) + 1, show_last_topic = true, last_post_topic_id = ?, last_post_topic_name = ?, date_last_post = NOW(), last_post_author_user_name = ? WHERE id = ?", event.TopicID, event.TopicName, username, event.SubforumID); err != nil {
			fmt.Printf("Error updating subforum topic count for character: %v\n", err)
		}
	})

	// Subscriber: Update active character count on status change
	Events.Subscribe(Events.CharacterStatusChanged, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterStatusChangedEvent)
		if !ok {
			return
		}
		wasActive := event.OldStatus == Entities.ActiveCharacter
		isActive := event.NewStatus == Entities.ActiveCharacter
		if wasActive == isActive {
			return
		}
		if isActive {
			_, _ = db.Exec("UPDATE global_stats SET stat_value = stat_value + 1 WHERE stat_name = 'total_active_character_number'")
		} else {
			_, _ = db.Exec("UPDATE global_stats SET stat_value = GREATEST(stat_value - 1, 0) WHERE stat_name = 'total_active_character_number'")
		}
	})

	// Subscriber: Decrement total_character_number for all characters wiped with the user
	Events.Subscribe(Events.UserWiped, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.UserWipedEvent)
		if !ok || event.CharacterCount == 0 {
			return
		}
		_, _ = db.Exec(
			"UPDATE global_stats SET stat_value = GREATEST(stat_value - ?, 0) WHERE stat_name = 'total_character_number'",
			event.CharacterCount,
		)
	})

	// Subscriber: Auto-deactivate episodes that had exactly 2 participants when one character is deactivated.
	Events.Subscribe(Events.CharacterStatusChanged, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterStatusChangedEvent)
		if !ok || event.NewStatus != Entities.InactiveCharacter {
			return
		}

		if err := DeactivateTwoPersonEpisodes(db, event.CharacterID); err != nil {
			fmt.Printf("Error auto-deactivating episodes of character %d: %v\n", event.CharacterID, err)
		}
	})

	// Subscriber 13: Post Welcome Message on Character Accepted
	Events.Subscribe(Events.CharacterAccepted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterAcceptedEvent)
		if !ok {
			return
		}

		// Get topic ID for the character
		var topicID int
		err := db.QueryRow("SELECT topic_id FROM character_base WHERE id = ?", event.CharacterID).Scan(&topicID)
		if err != nil {
			fmt.Printf("Error getting topic ID for welcome message: %v\n", err)
			return
		}

		// Insert welcome post from "System" (user_id = 1)
		res, err := db.Exec("INSERT INTO posts (topic_id, author_user_id, content, date_created) VALUES (?, 1, 'Welcome to the game!', NOW())", topicID)
		if err != nil {
			fmt.Printf("Error posting welcome message: %v\n", err)
			return
		}

		postID, _ := res.LastInsertId()

		// Notify anyone reading the topic (per-connection hub tracking for multi-tab correctness)
		topicIDStr := strconv.Itoa(topicID)
		userIDs := Services.SiteFor(db).Hub.GetUserIDsOnPage("topic", topicIDStr)

		// Fetch full post data for WebSocket
		fullPost, err := Services.GetPostById(int(postID), db, Features.IsCurrencyActive(db))
		if err == nil {
			notification := map[string]interface{}{
				"type": "post_created",
				"data": fullPost,
			}
			for _, uid := range userIDs {
				Services.SiteFor(db).Hub.SendNotification(uid, notification)
			}
		}
	})

	// Subscriber: Award currency on Character Accepted
	Events.Subscribe(Events.CharacterAccepted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterAcceptedEvent)
		if !ok {
			return
		}

		if !Features.IsCurrencyActive(db) {
			return
		}

		var amount int
		var isActive bool
		if err := db.QueryRow(
			"SELECT amount, is_active FROM currency_income_types WHERE `key` = 'currency_income_new_character'",
		).Scan(&amount, &isActive); err != nil || !isActive {
			return
		}

		tx, err := db.Begin()
		if err != nil {
			fmt.Printf("Error starting transaction for new character currency: %v\n", err)
			return
		}
		defer tx.Rollback()

		_, err = tx.Exec(
			"INSERT INTO currency_user_account (user_id, amount) VALUES (?, ?) ON DUPLICATE KEY UPDATE amount = amount + ?",
			event.UserID, amount, amount,
		)
		if err != nil {
			fmt.Printf("Error awarding currency for new character: %v\n", err)
			return
		}

		metadataJSON, _ := json.Marshal(map[string]int{"character_id": event.CharacterID})
		_, err = tx.Exec(
			"INSERT INTO currency_user_transactions (user_id, type, amount, datetime, status, income_type_key, metadata) VALUES (?, ?, ?, NOW(), ?, ?, ?)",
			event.UserID, Features.CurrencyTransactionIncome, amount, Features.CurrencyTransactionApproved, "currency_income_new_character", metadataJSON,
		)
		if err != nil {
			fmt.Printf("Error recording currency transaction for new character: %v\n", err)
			return
		}

		if err := tx.Commit(); err != nil {
			fmt.Printf("Error committing currency award for new character: %v\n", err)
			return
		}

		var newTotal int
		_ = db.QueryRow("SELECT amount FROM currency_user_account WHERE user_id = ?", event.UserID).Scan(&newTotal)

		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID:  event.UserID,
			Type:    "account_update",
			Message: fmt.Sprintf("You earned %d currency for your new character %s", amount, event.CharacterName),
			Data: Entities.NotificationAccountUpdate{
				IncomeTypeKey: "currency_income_new_character",
				Amount:        amount,
				TotalAmount:   newTotal,
			},
		})
	})

	// Subscriber 14: Send System Notification on Character Accepted
	Events.Subscribe(Events.CharacterAccepted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterAcceptedEvent)
		if !ok {
			return
		}

		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID:  event.UserID,
			Type:    "system",
			Message: fmt.Sprintf("Your character %s has been accepted", event.CharacterName),
			Data:    map[string]interface{}{"topic_id": event.TopicID},
		})
	})

	// Subscriber 15: Notify character owner to refresh so the new profile appears in post form
	Events.Subscribe(Events.CharacterAccepted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterAcceptedEvent)
		if !ok {
			return
		}
		Services.NotifyUserRefresh(event.UserID, db)
	})
}

// DeactivateTwoPersonEpisodes inactivates every active episode in which the character is one of exactly
// two participants, logs each change in topic_activity_log (game stats and the absence timer read it)
// and publishes TopicStatusChanged for topics that were not already inactive.
func DeactivateTwoPersonEpisodes(db *sql.DB, characterID int) error {
	rows, err := db.Query(`
		SELECT eb.id, eb.topic_id, t.subforum_id, t.status
		FROM episode_base eb
		JOIN topics t ON t.id = eb.topic_id
		WHERE eb.episode_status = ?
		  AND EXISTS (
		      SELECT 1 FROM episode_character ec
		      WHERE ec.episode_id = eb.id AND ec.character_id = ?
		  )
		  AND (SELECT COUNT(*) FROM episode_character ec2 WHERE ec2.episode_id = eb.id) = 2`,
		Entities.ActiveEpisode, characterID,
	)
	if err != nil {
		return fmt.Errorf("querying two-person episodes of character %d: %w", characterID, err)
	}
	var episodes []twoPersonEpisode
	for rows.Next() {
		var ep twoPersonEpisode
		if err := rows.Scan(&ep.id, &ep.topicID, &ep.subforumID, &ep.oldTopicStatus); err != nil {
			rows.Close()
			return fmt.Errorf("reading two-person episodes of character %d: %w", characterID, err)
		}
		episodes = append(episodes, ep)
	}
	rows.Close()

	for _, ep := range episodes {
		if err := deactivateEpisode(db, ep); err != nil {
			fmt.Printf("Error deactivating episode %d: %v\n", ep.id, err)
			continue
		}
		if ep.oldTopicStatus != int(Entities.InactiveTopic) {
			Events.Publish(db, Events.TopicStatusChanged, Events.TopicStatusChangedEvent{
				TopicID:    ep.topicID,
				SubforumID: ep.subforumID,
				OldStatus:  ep.oldTopicStatus,
				NewStatus:  int(Entities.InactiveTopic),
			})
		}
	}
	return nil
}

type twoPersonEpisode struct {
	id             int
	topicID        int64
	subforumID     int
	oldTopicStatus int
}

func deactivateEpisode(db *sql.DB, ep twoPersonEpisode) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec("UPDATE episode_base SET episode_status = ? WHERE id = ?", Entities.InactiveEpisode, ep.id); err != nil {
		return fmt.Errorf("updating episode status: %w", err)
	}
	if _, err := tx.Exec("UPDATE topics SET status = ? WHERE id = ?", Entities.InactiveTopic, ep.topicID); err != nil {
		return fmt.Errorf("updating topic %d status: %w", ep.topicID, err)
	}
	Services.AddTopicActivityLog(tx, 0, ep.topicID, "episode_status_changed", int(Entities.ActiveEpisode), int(Entities.InactiveEpisode))
	return tx.Commit()
}
