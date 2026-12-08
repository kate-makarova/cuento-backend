package EventHandlers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"strconv"
)

func RegisterReactionEventHandlers() {
	Events.Subscribe(Events.ReactionCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.ReactionCreatedEvent)
		if !ok {
			return
		}

		// 1. Notify the post author
		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID:  event.PostAuthorID,
			Type:    "reaction",
			Message: fmt.Sprintf("%s reacted to a post in %s", event.UserName, event.TopicName),
			Data: Entities.NotificationReaction{
				PostId:     event.PostID,
				TopicId:    event.TopicID,
				TopicName:  event.TopicName,
				ReactionId: event.ReactionID,
				Url:        event.Url,
				UserId:     event.UserID,
				UserName:   event.UserName,
			},
		})

		// 2. Broadcast reaction_created to everyone on this topic page.
		broadcastToTopicViewers(db, event.TopicID, map[string]interface{}{
			"type": "reaction_created",
			"data": map[string]interface{}{
				"post_id":     event.PostID,
				"reaction_id": event.ReactionID,
				"url":         event.Url,
				"user_id":     event.UserID,
				"user_name":   event.UserName,
			},
		})
	})

	Events.Subscribe(Events.ReactionDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.ReactionDeletedEvent)
		if !ok {
			return
		}
		broadcastToTopicViewers(db, event.TopicID, map[string]interface{}{
			"type": "reaction_deleted",
			"data": map[string]interface{}{
				"post_id":     event.PostID,
				"reaction_id": event.ReactionID,
				"user_id":     event.UserID,
			},
		})
	})
}

// broadcastToTopicViewers sends payload to everyone on the topic page.
// Per-connection hub tracking means multi-tab users aren't missed.
func broadcastToTopicViewers(db *sql.DB, topicID int64, payload map[string]interface{}) {
	hub := Services.SiteFor(db).Hub
	for _, uid := range hub.GetUserIDsOnPage("topic", strconv.FormatInt(topicID, 10)) {
		hub.SendNotification(uid, payload)
	}
}
