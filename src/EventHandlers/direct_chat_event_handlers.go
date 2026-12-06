package EventHandlers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

func RegisterDirectChatEventHandlers() {
	Events.Subscribe(Events.DirectMessageCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.DirectMessageCreatedEvent)
		if !ok {
			return
		}

		// Get sender info
		var username string
		var avatar *string
		err := db.QueryRow("SELECT username, avatar FROM users WHERE id = ?", event.SenderID).Scan(&username, &avatar)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error fetching sender info for direct message event: %v", err)
			return
		}

		// Get all participants of this chat along with their block date
		rows, err := db.Query(
			"SELECT user_id, chat_blocked_since_date FROM direct_chat_users WHERE direct_chat_id = ?",
			event.ChatID,
		)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error fetching direct chat participants: %v", err)
			return
		}
		defer rows.Close()

		chatIDStr := strconv.Itoa(event.ChatID)

		for rows.Next() {
			var participantID int
			var blockedSince *time.Time
			if err := rows.Scan(&participantID, &blockedSince); err != nil {
				continue
			}

			// Skip notification if the message is newer than the block date
			if blockedSince != nil && event.DateSend.After(*blockedSince) {
				continue
			}

			key := event.KeyReceiver
			if participantID == event.SenderID {
				key = event.KeyAuthor
			}

			locale := Services.GetUserLocale(participantID, db)
			wsNotification := map[string]interface{}{
				"type": "direct_message_created",
				"data": map[string]interface{}{
					"id":                  event.MessageID,
					"chat_id":             event.ChatID,
					"user_id":             event.SenderID,
					"username":            username,
					"avatar":              avatar,
					"date_send":           event.DateSend,
					"date_send_localized": Services.LocalizeTimeForUser(event.DateSend, locale),
					"date_received":       nil,
					"ciphertext":          event.Ciphertext,
					"iv":                  event.IV,
					"key":                 key,
				},
			}

			Services.SiteFor(db).Hub.SendNotification(participantID, wsNotification)

			// For receivers (not the sender), create a DB notification unless they have this specific chat open
			if participantID != event.SenderID {
				activity := Services.SiteFor(db).Activity.GetUserActivity(participantID)
				isViewingThisChat := activity != nil &&
					activity.CurrentPageType == "direct_chat" &&
					activity.CurrentPageId == chatIDStr

				if !isViewingThisChat {
					notification := saveDirectMessageNotification(db, participantID, event.ChatID, username, avatar)
					if activity != nil && notification != nil {
						// User is online but not viewing this chat — send via WebSocket.
						Services.SiteFor(db).Hub.SendNotification(participantID, map[string]interface{}{
							"type": "notification",
							"data": notification,
						})
					} else if activity == nil {
						// User is offline — send a push with chat_id so the client can
						// deep-link directly to the conversation.
						var disablePush bool
						if err := db.QueryRow(
							"SELECT disable_push FROM user_notification_setting WHERE user_id = ? AND notification_type = 'direct_message'",
							participantID,
						).Scan(&disablePush); err != nil {
							Services.LogDBError(db, "querying user_notification_setting", err)
						}
						if !disablePush {
							go Services.SendPushToUser(
								db, participantID, "direct_message", "New direct message",
								fmt.Sprintf("New message from %s", username),
								map[string]interface{}{"chat_id": event.ChatID, "username": username, "avatar": avatar},
							)
						}
					}
				}
			}
		}
	})
}

func saveDirectMessageNotification(db *sql.DB, receiverID int, chatID int, senderUsername string, senderAvatar *string) *Entities.DirectMessageNotification {
	message := fmt.Sprintf("New message from %s", senderUsername)
	dataJSON, err := json.Marshal(Entities.NotificationDirectMessage{
		ChatId:   chatID,
		Username: senderUsername,
		Avatar:   senderAvatar,
	})
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error marshaling direct message notification data: %v", err)
		return nil
	}

	res, err := db.Exec(
		"INSERT INTO notifications (user_id, type, title, message, data, date_created, is_read) VALUES (?, 'direct_message', 'New direct message', ?, ?, NOW(), FALSE)",
		receiverID, message, dataJSON,
	)
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error saving direct message notification to DB: %v", err)
		return nil
	}

	notificationID, _ := res.LastInsertId()
	return &Entities.DirectMessageNotification{
		NotificationBase: Entities.NotificationBase{
			Id:          int(notificationID),
			UserId:      receiverID,
			Type:        "direct_message",
			Title:       "New direct message",
			Message:     message,
			DateCreated: time.Now(),
			IsRead:      false,
		},
		Data: Entities.NotificationDirectMessage{
			ChatId:   chatID,
			Username: senderUsername,
			Avatar:   senderAvatar,
		},
	}
}
