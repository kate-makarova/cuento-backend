package EventHandlers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Features"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"strconv"
)

func RegisterPostEventHandlers() {
	// Subscriber 5: Notify New Post in Topic
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok {
			return
		}

		// Handle both post_created and post_updated
		msgType := event.Type
		if msgType == "" {
			msgType = "post_created"
		}

		// Get all users who have at least one connection on this topic page.
		// Use the hub's per-connection tracking so multiple tabs work correctly:
		// a user on the topic in Tab A still receives the event even if their most
		// recent page_change came from Tab B on a different page.
		topicIDStr := strconv.FormatInt(event.TopicID, 10)
		userIDs := Services.SiteFor(db).Hub.GetUserIDsOnPage("topic", topicIDStr)

		var totalPosts int
		if err := db.QueryRow(
			"SELECT COUNT(*) FROM posts WHERE topic_id = ? AND (is_deleted IS NULL OR is_deleted != 1)",
			event.TopicID,
		).Scan(&totalPosts); err != nil {
			Services.LogDBError(db, "querying posts", err)
		}

		// Render base HTML once (parse + NPC resolution + linkify), then apply hide blocks per user
		domain, _ := Services.GetGlobalSetting("domain", db)
		baseHtml := Services.LinkifyURLs(Services.ResolveNPCPlaceholders(Services.ParseBBCode(event.Post.Content), db), domain, db)

		// Send to each user on the page with their localized date and per-user CanEdit
		for _, uid := range userIDs {
			userPost := event.Post
			userPost.ContentHtml = Services.ProcessHideBlocks(baseHtml, uid, int(event.TopicID), db)
			userPost.DateCreatedLocalized = Services.LocalizeTimeForUser(userPost.DateCreated, Services.GetUserLocale(uid, db))

			canEdit := false
			if uid != 0 {
				if uid == userPost.AuthorUserId {
					perm := fmt.Sprintf("subforum_edit_own_post:%d", event.SubforumID)
					if hasPerm, err := Services.HasPermission(uid, perm, db); err == nil && hasPerm {
						canEdit = true
					}
				} else {
					perm := fmt.Sprintf("subforum_edit_others_post:%d", event.SubforumID)
					if hasPerm, err := Services.HasPermission(uid, perm, db); err == nil && hasPerm {
						canEdit = true
					}
				}
			}
			userPost.CanEdit = &canEdit

			Services.SiteFor(db).Hub.SendNotification(uid, map[string]interface{}{
				"type":        msgType,
				"data":        userPost,
				"total_posts": totalPosts,
			})
		}
	})

	// Subscriber 6: Update Stats on Post Created (also for a topic's opening post)
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok || event.Type != "post_created" {
			return
		}
		CountCreatedPost(db, event)
	})

	// Subscriber: Update character stats on episode post created
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok || event.Type != "post_created" {
			return
		}

		if event.Post.CharacterProfile == nil || event.Post.CharacterProfile.CharacterId == nil {
			return
		}

		var topicType Entities.TopicType
		err := db.QueryRow("SELECT type FROM topics WHERE id = ?", event.TopicID).Scan(&topicType)
		if err != nil || topicType != Entities.EpisodeTopic {
			return
		}

		_, err = db.Exec(
			"UPDATE character_base SET total_posts = total_posts + 1, date_last_post = ? WHERE id = ?",
			event.Post.DateCreated, *event.Post.CharacterProfile.CharacterId,
		)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error updating character stats: %v", err)
		}
	})

	// Subscriber: Increment the author's post count (also for a topic's opening post), then emit PostCountUpdated.
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok || event.Type != "post_created" || event.Post.AuthorUserId == 0 {
			return
		}

		postCount, isGame, err := IncrementUserPostCount(db, event)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error updating user post count: %v", err)
			return
		}

		Events.Publish(db, Events.PostCountUpdated, Events.PostCountUpdatedEvent{
			UserID:     event.Post.AuthorUserId,
			TopicID:    event.TopicID,
			SubforumID: event.SubforumID,
			Post:       event.Post,
			PostCount:  postCount,
			IsGame:     isGame,
		})
	})

	// Subscriber: Award currency for post milestones (100/500/1000).
	// Listens to PostCountUpdated so the count is guaranteed to be already incremented.
	Events.Subscribe(Events.PostCountUpdated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCountUpdatedEvent)
		if !ok || !Features.IsCurrencyActive(db) {
			return
		}

		var milestones postMilestones
		if event.IsGame {
			milestones = postMilestones{
				{1000, "currency_income_1000_game_posts"},
				{500, "currency_income_500_game_posts"},
				{100, "currency_income_100_game_posts"},
			}
		} else {
			milestones = postMilestones{
				{1000, "currency_income_1000_general_posts"},
				{500, "currency_income_500_general_posts"},
				{100, "currency_income_100_general_posts"},
			}
		}

		postCount := event.PostCount
		for _, m := range milestones {
			if postCount == 0 || postCount%m.threshold != 0 {
				continue
			}
			// A deleted post lowers the count, so the same count can be reached again: pay it once.
			if paid, err := MilestoneAlreadyPaid(db, event.UserID, milestones.keys(), postCount); err != nil || paid {
				if err != nil {
					Logging.Errorf(Services.InstanceOf(db), "Error checking paid milestones: %v", err)
				}
				return
			}
			var amount int
			var isActive bool
			err := db.QueryRow("SELECT amount, is_active FROM currency_income_types WHERE `key` = ?", m.key).Scan(&amount, &isActive)
			if err != nil || !isActive {
				continue
			}

			tx, err := db.Begin()
			if err != nil {
				Logging.Errorf(Services.InstanceOf(db), "Error starting milestone transaction: %v", err)
				return
			}
			defer tx.Rollback()

			if err := recordCurrencyTransaction(tx, event.UserID, Features.CurrencyTransactionIncome, amount, m.key, map[string]int{"post_count": postCount}); err != nil {
				Logging.Errorf(Services.InstanceOf(db), "Error awarding milestone currency: %v", err)
				return
			}

			if err := tx.Commit(); err != nil {
				Logging.Errorf(Services.InstanceOf(db), "Error committing milestone transaction: %v", err)
				return
			}

			var newTotal int
			if err := db.QueryRow("SELECT amount FROM currency_user_account WHERE user_id = ?", event.UserID).Scan(&newTotal); err != nil {
				Services.LogDBError(db, "querying currency_user_account", err)
			}

			Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
				UserID:  event.UserID,
				Type:    "account_update",
				Message: fmt.Sprintf("You earned %d currency for reaching %d posts", amount, m.threshold),
				Data: Entities.NotificationAccountUpdate{
					IncomeTypeKey: m.key,
					Amount:        amount,
					TotalAmount:   newTotal,
					PostId:        event.Post.Id,
					TopicId:       int(event.TopicID),
				},
			})
			break // Only award the highest applicable milestone
		}
	})

	// Subscriber 11: Send Game Notifications for Episode Posts
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok || event.Type != "post_created" {
			return
		}

		// 1. Check if topic type is episode
		var topicType Entities.TopicType
		var topicTitle string
		err := db.QueryRow("SELECT type, name FROM topics WHERE id = ?", event.TopicID).Scan(&topicType, &topicTitle)
		if err != nil || topicType != Entities.EpisodeTopic {
			return
		}

		// 2. Get author character ID
		var authorCharacterID int
		if event.Post.CharacterProfile != nil && event.Post.CharacterProfile.CharacterId != nil {
			authorCharacterID = *event.Post.CharacterProfile.CharacterId
		} else {
			return
		}

		// 3. Get all participants of the episode
		query := `
			SELECT cb.user_id, cb.id as character_id, cb.name as character_name
			FROM character_base cb
			JOIN episode_character ec ON cb.id = ec.character_id
			JOIN episode_base e ON ec.episode_id = e.id
			WHERE e.topic_id = ? AND cb.user_id != ?
		`
		rows, err := db.Query(query, event.TopicID, event.Post.AuthorUserId)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error fetching episode participants: %v", err)
			return
		}
		defer rows.Close()

		authorCharacterName := ""
		if event.Post.CharacterProfile != nil {
			authorCharacterName = event.Post.CharacterProfile.CharacterName
		}

		for rows.Next() {
			var participantUserID int
			var participantCharacterID int
			var participantCharacterName string
			if err := rows.Scan(&participantUserID, &participantCharacterID, &participantCharacterName); err == nil {
				gameData := Entities.NotificationGame{
					TopicId:           int(event.TopicID),
					TopicName:         topicTitle,
					PostId:            event.Post.Id,
					Type:              "post_created",
					UserCharacterId:   participantCharacterID,
					UserCharacterName: participantCharacterName,
					CharacterId:       authorCharacterID,
					CharacterName:     authorCharacterName,
				}

				Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
					UserID:  participantUserID,
					Type:    "game",
					Message: fmt.Sprintf("New [post in scene %s] by %s", topicTitle, event.Post.CharacterProfile.CharacterName),
					Data:    gameData,
				})
			}
		}
	})

	// Subscriber: Decrement stats on post deleted
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok || event.Type != "post_deleted" {
			return
		}

		// 1. Determine topic type.
		var topicType Entities.TopicType
		if err := db.QueryRow("SELECT type FROM topics WHERE id = ?", event.TopicID).Scan(&topicType); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error fetching topic type on post delete: %v", err)
			return
		}

		// 2. Decrement global stats.
		if _, err := db.Exec("UPDATE global_stats SET stat_value = GREATEST(stat_value - 1, 0) WHERE stat_name = 'total_post_number'"); err != nil {
			Services.LogDBError(db, "updating global_stats", err)
		}
		if topicType == Entities.EpisodeTopic {
			if _, err := db.Exec("UPDATE global_stats SET stat_value = GREATEST(stat_value - 1, 0) WHERE stat_name = 'total_episode_post_number'"); err != nil {
				Services.LogDBError(db, "updating global_stats", err)
			}
		}

		// 3. Recalculate topic stats (post count + last post).
		if _, err := db.Exec(`
			UPDATE topics SET
				post_number            = (SELECT COUNT(*) FROM posts WHERE topic_id = ? AND COALESCE(is_deleted, 0) != 1),
				date_last_post         = (SELECT MAX(date_created) FROM posts WHERE topic_id = ? AND COALESCE(is_deleted, 0) != 1),
				last_post_author_user_id = (SELECT author_user_id FROM posts WHERE topic_id = ? AND COALESCE(is_deleted, 0) != 1 ORDER BY date_created DESC LIMIT 1)
			WHERE id = ?`,
			event.TopicID, event.TopicID, event.TopicID, event.TopicID); err != nil {
			Services.LogDBError(db, "updating topics", err)
		}

		// 4. Recalculate subforum stats (post count + last post).
		refreshSubforumStats(db, event.SubforumID)
		Events.Publish(db, Events.SubforumUpdated, Events.SubforumUpdatedEvent{SubforumID: event.SubforumID})

		// 5. Decrement author's post count.
		if topicType == Entities.EpisodeTopic {
			if _, err := db.Exec("UPDATE users SET total_posts = GREATEST(total_posts - 1, 0) WHERE id = ?", event.Post.AuthorUserId); err != nil {
				Services.LogDBError(db, "updating users", err)
			}
		} else {
			if _, err := db.Exec("UPDATE users SET total_general_posts = GREATEST(total_general_posts - 1, 0) WHERE id = ?", event.Post.AuthorUserId); err != nil {
				Services.LogDBError(db, "updating users", err)
			}
		}

		// 6. Decrement character post count (episode posts only).
		if topicType == Entities.EpisodeTopic {
			var characterID int64
			err := db.QueryRow(`
				SELECT cpb.character_id FROM posts p
				JOIN character_profile_base cpb ON cpb.id = p.character_profile_id
				WHERE p.id = ?`, event.Post.Id).Scan(&characterID)
			if err == nil && characterID > 0 {
				if err := DecrementCharacterPostStats(db, characterID); err != nil {
					Logging.Errorf(Services.InstanceOf(db), "Error updating character stats on post delete: %v", err)
				}
			}
		}
	})

	// Subscriber: Take back the game post reward when the post is deleted
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok || event.Type != "post_deleted" {
			return
		}
		reversal, err := ReverseGamePostReward(db, event.Post.Id)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error reversing reward of deleted post %d: %v", event.Post.Id, err)
			return
		}
		if reversal == nil {
			return
		}
		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID:  reversal.UserID,
			Type:    "account_update",
			Message: fmt.Sprintf("You lost %d currency for a deleted scene post", reversal.Amount),
			Data: Entities.NotificationAccountUpdate{
				IncomeTypeKey: CurrencySpendPostDelete,
				Amount:        reversal.Amount,
				TotalAmount:   reversal.TotalAmount,
				PostId:        event.Post.Id,
				TopicId:       reversal.TopicID,
			},
		})
	})

	// Subscriber: Update mask stats on episode post created
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok || event.Type != "post_created" {
			return
		}

		if event.Post.CharacterProfile == nil || event.Post.CharacterProfile.IsMask == nil || !*event.Post.CharacterProfile.IsMask {
			return
		}

		var topicType Entities.TopicType
		if err := db.QueryRow("SELECT type FROM topics WHERE id = ?", event.TopicID).Scan(&topicType); err != nil || topicType != Entities.EpisodeTopic {
			return
		}

		_, err := db.Exec(`
			INSERT INTO mask_stats (user_id, total_posts, date_last_post)
			VALUES (?, 1, ?)
			ON DUPLICATE KEY UPDATE
				total_posts    = total_posts + 1,
				date_last_post = ?
		`, event.Post.AuthorUserId, event.Post.DateCreated, event.Post.DateCreated)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error updating mask stats: %v", err)
		}

		// The author's total_posts is incremented by the user post count subscriber, for masks too.
		if !Features.IsCurrencyActive(db) {
			return
		}

		var amount int
		var isActive bool
		if err := db.QueryRow(
			"SELECT amount, is_active FROM currency_income_types WHERE `key` = 'currency_income_game_post'",
		).Scan(&amount, &isActive); err != nil || !isActive {
			return
		}

		tx, err := db.Begin()
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error starting mask currency transaction: %v", err)
			return
		}
		defer tx.Rollback()

		err = recordCurrencyTransaction(tx, event.Post.AuthorUserId, Features.CurrencyTransactionIncome, amount, "currency_income_game_post",
			map[string]int{"topic_id": int(event.TopicID), "post_id": event.Post.Id})
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error writing mask currency transaction: %v", err)
			return
		}

		if err := tx.Commit(); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error committing mask currency transaction: %v", err)
			return
		}

		var newTotal int
		if err := db.QueryRow("SELECT amount FROM currency_user_account WHERE user_id = ?", event.Post.AuthorUserId).Scan(&newTotal); err != nil {
			Services.LogDBError(db, "querying currency_user_account", err)
		}

		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID:  event.Post.AuthorUserId,
			Type:    "account_update",
			Message: fmt.Sprintf("You earned %d currency for your scene post", amount),
			Data: Entities.NotificationAccountUpdate{
				IncomeTypeKey: "currency_income_game_post",
				Amount:        amount,
				TotalAmount:   newTotal,
				PostId:        event.Post.Id,
				TopicId:       int(event.TopicID),
			},
		})
	})

	// Subscriber: Award currency for episode post
	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok || event.Type != "post_created" {
			return
		}

		if event.Post.AuthorUserId == 0 {
			return
		}

		// Mask posts are handled by the dedicated mask subscriber below
		if event.Post.CharacterProfile != nil && event.Post.CharacterProfile.IsMask != nil && *event.Post.CharacterProfile.IsMask {
			return
		}

		var topicType Entities.TopicType
		if err := db.QueryRow("SELECT type FROM topics WHERE id = ?", event.TopicID).Scan(&topicType); err != nil || topicType != Entities.EpisodeTopic {
			return
		}

		if !Features.IsCurrencyActive(db) {
			return
		}

		var amount int
		var isActive bool
		err := db.QueryRow(
			"SELECT amount, is_active FROM currency_income_types WHERE `key` = 'currency_income_game_post'",
		).Scan(&amount, &isActive)
		if err != nil || !isActive {
			return
		}

		tx, err := db.Begin()
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error starting transaction for currency award: %v", err)
			return
		}
		defer tx.Rollback()

		err = recordCurrencyTransaction(tx, event.Post.AuthorUserId, Features.CurrencyTransactionIncome, amount, "currency_income_game_post",
			map[string]int{"topic_id": int(event.TopicID), "post_id": event.Post.Id})
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error writing currency transaction record: %v", err)
			return
		}

		if err := tx.Commit(); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error committing currency award transaction: %v", err)
			return
		}

		var newTotal int
		if err := db.QueryRow("SELECT amount FROM currency_user_account WHERE user_id = ?", event.Post.AuthorUserId).Scan(&newTotal); err != nil {
			Services.LogDBError(db, "querying currency_user_account", err)
		}

		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID:  event.Post.AuthorUserId,
			Type:    "account_update",
			Message: fmt.Sprintf("You earned %d currency for your scene post", amount),
			Data: Entities.NotificationAccountUpdate{
				IncomeTypeKey: "currency_income_game_post",
				Amount:        amount,
				TotalAmount:   newTotal,
				PostId:        event.Post.Id,
				TopicId:       int(event.TopicID),
			},
		})
	})

	// Subscriber: Recalculate topic and subforum stats when posts are moved
	Events.Subscribe(Events.PostsMoved, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostsMovedEvent)
		if !ok {
			return
		}

		allTopicIDs := append(event.SourceTopicIDs, event.TargetTopicID)
		for _, topicID := range allTopicIDs {
			if _, err := db.Exec(`
				UPDATE topics SET
					post_number              = (SELECT COUNT(*) FROM posts WHERE topic_id = ? AND COALESCE(is_deleted, 0) != 1),
					date_last_post           = (SELECT MAX(date_created) FROM posts WHERE topic_id = ? AND COALESCE(is_deleted, 0) != 1),
					last_post_author_user_id = (SELECT author_user_id FROM posts WHERE topic_id = ? AND COALESCE(is_deleted, 0) != 1 ORDER BY date_created DESC LIMIT 1)
				WHERE id = ?`,
				topicID, topicID, topicID, topicID); err != nil {
				Services.LogDBError(db, "updating topics", err)
			}
		}

		// Mark target topic as full if the cap is now reached.
		var targetPostNumber int
		var targetTopicName string
		var targetSubforumID int
		if err := db.QueryRow(
			"SELECT post_number, name, subforum_id FROM topics WHERE id = ?",
			event.TargetTopicID,
		).Scan(&targetPostNumber, &targetTopicName, &targetSubforumID); err == nil {
			if targetPostNumber >= Entities.TopicPostCap {
				if _, err := db.Exec(
					"UPDATE topics SET status = ? WHERE id = ? AND status != ?",
					Entities.FullTopic, event.TargetTopicID, Entities.FullTopic,
				); err != nil {
					Services.LogDBError(db, "updating topics", err)
				}
				Events.Publish(db, Events.TopicFull, Events.TopicFullEvent{
					TopicID:    int64(event.TargetTopicID),
					SubforumID: targetSubforumID,
					TopicName:  targetTopicName,
				})
			}
		}

		for _, subforumID := range event.AffectedSubforumIDs {
			refreshSubforumStats(db, subforumID)
			Events.Publish(db, Events.SubforumUpdated, Events.SubforumUpdatedEvent{SubforumID: subforumID})
		}
	})

	// Subscriber: Adjust character stats when a post's character profile is changed
	Events.Subscribe(Events.PostProfileChanged, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostProfileChangedEvent)
		if !ok {
			return
		}

		var topicType Entities.TopicType
		if err := db.QueryRow("SELECT type FROM topics WHERE id = ?", event.TopicID).Scan(&topicType); err != nil || topicType != Entities.EpisodeTopic {
			return
		}

		if event.OldCharacterID != nil {
			if err := DecrementCharacterPostStats(db, int64(*event.OldCharacterID)); err != nil {
				Logging.Errorf(Services.InstanceOf(db), "Error updating old character stats on profile change: %v", err)
			}
		}

		if event.NewCharacterID != nil {
			if _, err := db.Exec(
				"UPDATE character_base SET total_posts = total_posts + 1, date_last_post = GREATEST(COALESCE(date_last_post, ?), ?) WHERE id = ?",
				event.PostDateCreated, event.PostDateCreated, *event.NewCharacterID,
			); err != nil {
				Services.LogDBError(db, "updating character_base", err)
			}
		}
	})

}

// DecrementCharacterPostStats lowers a character's post count by one after one of its posts was
// deleted or given to another character, and recomputes date_last_post from the posts it still has.
func DecrementCharacterPostStats(db *sql.DB, characterID int64) error {
	_, err := db.Exec(`
		UPDATE character_base SET
			total_posts    = GREATEST(total_posts - 1, 0),
			date_last_post = (SELECT MAX(p.date_created) FROM posts p
			                  JOIN character_profile_base cpb ON cpb.id = p.character_profile_id
			                  WHERE cpb.character_id = ? AND COALESCE(p.is_deleted, 0) != 1)
		WHERE id = ?`, characterID, characterID)
	if err != nil {
		return fmt.Errorf("decrementing post stats of character %d: %w", characterID, err)
	}
	return nil
}

// CountCreatedPost adds a new post to the forum, topic and subforum post counts and last-post fields,
// and publishes TopicFull when the post reaches the cap and SubforumUpdated.
func CountCreatedPost(db *sql.DB, event Events.PostCreatedEvent) {
	// 1. Update Global Stats
	_, err := db.Exec("UPDATE global_stats SET stat_value = stat_value + 1 WHERE stat_name = 'total_post_number'")
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error updating global post stats: %v", err)
	}

	// Check if topic is an episode
	var topicType Entities.TopicType
	err = db.QueryRow("SELECT type FROM topics WHERE id = ?", event.TopicID).Scan(&topicType)
	if err == nil && topicType == Entities.EpisodeTopic {
		_, err = db.Exec("UPDATE global_stats SET stat_value = stat_value + 1 WHERE stat_name = 'total_episode_post_number'")
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error updating global episode post stats: %v", err)
		}
	}

	// 2. Update Topic Stats — also set status to Full when the post cap is reached
	_, err = db.Exec(`
		UPDATE topics
		SET post_number = post_number + 1,
		    date_last_post = NOW(),
		    last_post_author_user_id = ?,
		    status = CASE WHEN post_number + 1 >= ? THEN ? ELSE status END
		WHERE id = ?`,
		event.Post.AuthorUserId, Entities.TopicPostCap, Entities.FullTopic, event.TopicID)
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error updating topic stats: %v", err)
	}

	var newPostNumber int
	var topicName string
	if err := db.QueryRow("SELECT post_number, name FROM topics WHERE id = ?", event.TopicID).Scan(&newPostNumber, &topicName); err == nil {
		if newPostNumber == Entities.TopicPostCap {
			Events.Publish(db, Events.TopicFull, Events.TopicFullEvent{
				TopicID:             event.TopicID,
				SubforumID:          event.SubforumID,
				TopicName:           topicName,
				TriggeredByUser:     event.Post.AuthorUserId,
				TriggeredByPostDate: event.Post.DateCreated,
			})
		}
	}

	// 3. Update Subforum Stats
	var username string
	err = db.QueryRow("SELECT username FROM users WHERE id = ?", event.Post.AuthorUserId).Scan(&username)
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error fetching username for stats: %v", err)
		return
	}

	var topicTitle string
	err = db.QueryRow("SELECT name FROM topics WHERE id = ?", event.TopicID).Scan(&topicTitle)
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error fetching topic title for stats: %v", err)
		return
	}

	_, err = db.Exec("UPDATE subforums SET post_number = COALESCE(post_number, 0) + 1, last_post_topic_id = ?, last_post_topic_name = ?, last_post_id = ?, date_last_post = NOW(), last_post_author_user_name = ?, show_last_topic = false WHERE id = ?",
		event.TopicID, topicTitle, event.Post.Id, username, event.SubforumID)
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error updating subforum stats: %v", err)
	}

	Events.Publish(db, Events.SubforumUpdated, Events.SubforumUpdatedEvent{SubforumID: event.SubforumID})
}

// IncrementUserPostCount adds the post to its author's game post count (episode topics) or general
// post count (every other topic) and returns the new count.
func IncrementUserPostCount(db *sql.DB, event Events.PostCreatedEvent) (postCount int, isGame bool, err error) {
	var topicType Entities.TopicType
	if err := db.QueryRow("SELECT type FROM topics WHERE id = ?", event.TopicID).Scan(&topicType); err != nil {
		return 0, false, fmt.Errorf("loading type of topic %d: %w", event.TopicID, err)
	}
	isGame = topicType == Entities.EpisodeTopic
	column := "total_general_posts"
	if isGame {
		column = "total_posts"
	}
	// column is one of two constants above, never user input.
	if _, err := db.Exec("UPDATE users SET "+column+" = "+column+" + 1 WHERE id = ?", event.Post.AuthorUserId); err != nil {
		return 0, isGame, fmt.Errorf("incrementing %s of user %d: %w", column, event.Post.AuthorUserId, err)
	}
	if err := db.QueryRow("SELECT "+column+" FROM users WHERE id = ?", event.Post.AuthorUserId).Scan(&postCount); err != nil {
		return 0, isGame, fmt.Errorf("reading %s of user %d: %w", column, event.Post.AuthorUserId, err)
	}
	return postCount, isGame, nil
}
