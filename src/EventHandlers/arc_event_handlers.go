package EventHandlers

import (
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
)

func RegisterArcEventHandlers() {
	Events.Subscribe(Events.ArcCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.ArcCreatedEvent)
		if !ok {
			return
		}

		description := "A private subforum for Game Masters of the story arc " + event.Title
		res, err := db.Exec(
			"INSERT INTO subforums (name, description, is_private) VALUES (?, ?, 1)",
			event.Title, description,
		)
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "ArcCreated: failed to create subforum: %v", err)
			return
		}

		subforumID, _ := res.LastInsertId()

		if _, err := db.Exec("UPDATE arcs SET subforum_id = ? WHERE id = ?", subforumID, event.ArcID); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "ArcCreated: failed to link subforum to arc: %v", err)
			return
		}

		for _, userID := range event.GMUserIDs {
			if _, err := db.Exec(
				"INSERT IGNORE INTO private_subforum_users (subforum_id, user_id) VALUES (?, ?)",
				subforumID, userID,
			); err != nil {
				Logging.Errorf(Services.InstanceOf(db), "ArcCreated: failed to add GM %d to private subforum: %v", userID, err)
			}
		}
	})

	Events.Subscribe(Events.ArcGMsUpdated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.ArcGMsUpdatedEvent)
		if !ok {
			return
		}

		var subforumID sql.NullInt64
		if err := db.QueryRow("SELECT subforum_id FROM arcs WHERE id = ?", event.ArcID).Scan(&subforumID); err != nil || !subforumID.Valid {
			return
		}
		sfID := subforumID.Int64

		prevSet := make(map[int]bool, len(event.PrevGMUserIDs))
		for _, id := range event.PrevGMUserIDs {
			prevSet[id] = true
		}
		newSet := make(map[int]bool, len(event.NewGMUserIDs))
		for _, id := range event.NewGMUserIDs {
			newSet[id] = true
		}

		for id := range newSet {
			if !prevSet[id] {
				if _, err := db.Exec(
					"INSERT IGNORE INTO private_subforum_users (subforum_id, user_id) VALUES (?, ?)",
					sfID, id,
				); err != nil {
					Logging.Errorf(Services.InstanceOf(db), "ArcGMsUpdated: failed to add GM %d: %v", id, err)
				}
			}
		}

		for id := range prevSet {
			if !newSet[id] {
				if _, err := db.Exec(
					"DELETE FROM private_subforum_users WHERE subforum_id = ? AND user_id = ?",
					sfID, id,
				); err != nil {
					Logging.Errorf(Services.InstanceOf(db), "ArcGMsUpdated: failed to remove GM %d: %v", id, err)
				}
			}
		}
	})
}
