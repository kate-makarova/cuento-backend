package EventHandlers

import (
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
)

func RegisterWorkflowEventHandlers() {
	Events.Subscribe(Events.TopicFull, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicFullEvent)
		if !ok {
			return
		}
		dispatchWorkflows(db, string(Events.TopicFull), event.TopicID, event.SubforumID, nil)
	})

	Events.Subscribe(Events.TopicStatusChanged, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicStatusChangedEvent)
		if !ok {
			return
		}
		dispatchWorkflows(db, string(Events.TopicStatusChanged), event.TopicID, event.SubforumID,
			matchStatusChange(event.OldStatus, event.NewStatus))
	})

	Events.Subscribe(Events.EpisodeStatusChanged, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeStatusChangedEvent)
		if !ok {
			return
		}
		dispatchWorkflows(db, string(Events.EpisodeStatusChanged), event.TopicID, event.SubforumID,
			matchStatusChange(int(event.OldStatus), int(event.NewStatus)))
	})

	Events.Subscribe(Events.WantedCharacterStatusChanged, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.WantedCharacterStatusChangedEvent)
		if !ok {
			return
		}
		dispatchWorkflows(db, string(Events.WantedCharacterStatusChanged), event.TopicID, event.SubforumID,
			matchStatusChange(int(event.OldStatus), int(event.NewStatus)))
	})

	Events.Subscribe(Events.CharacterStatusChanged, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterStatusChangedEvent)
		if !ok {
			return
		}
		// Publishers of CharacterStatusChanged do not all know the sheet topic, so it is resolved here.
		var topicID int64
		var subforumID int
		err := db.QueryRow(
			"SELECT t.id, t.subforum_id FROM character_base cb JOIN topics t ON t.id = cb.topic_id WHERE cb.id = ?",
			event.CharacterID,
		).Scan(&topicID, &subforumID)
		if err == sql.ErrNoRows {
			return
		}
		if err != nil {
			Logging.Errorf(Services.InstanceOf(db), "WorkflowHandler: loading sheet topic of character %d: %v", event.CharacterID, err)
			return
		}
		dispatchWorkflows(db, string(Events.CharacterStatusChanged), topicID, subforumID,
			matchStatusChange(int(event.OldStatus), int(event.NewStatus)))
	})
}

// matchStatusChange returns an event_config filter for status-change triggers. Both
// old_status and new_status are optional; a missing one matches any value. A config
// that is not valid JSON matches nothing, so a broken filter never runs its action.
func matchStatusChange(oldStatus, newStatus int) func(json.RawMessage) bool {
	return func(eventConfig json.RawMessage) bool {
		var cfg struct {
			OldStatus *int `json:"old_status"`
			NewStatus *int `json:"new_status"`
		}
		if err := json.Unmarshal(eventConfig, &cfg); err != nil {
			return false
		}
		if cfg.OldStatus != nil && *cfg.OldStatus != oldStatus {
			return false
		}
		return cfg.NewStatus == nil || *cfg.NewStatus == newStatus
	}
}

func dispatchWorkflows(db *sql.DB, eventName string, topicID int64, subforumID int, matchEventConfig func(json.RawMessage) bool) {
	rows, err := db.Query(
		"SELECT subforum_ids, handler_function, config, event_config FROM workflows WHERE event_name = ?",
		eventName,
	)
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "WorkflowHandler: failed to query workflows: %v", err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var subforumIDs, handlerName string
		var config json.RawMessage
		var eventConfigRaw []byte
		if err := rows.Scan(&subforumIDs, &handlerName, &config, &eventConfigRaw); err != nil {
			continue
		}
		if !subforumInList(subforumID, subforumIDs) {
			continue
		}
		if matchEventConfig != nil && len(eventConfigRaw) > 0 {
			if !matchEventConfig(json.RawMessage(eventConfigRaw)) {
				continue
			}
		}
		handler, ok := workflowHandlers[handlerName]
		if !ok {
			Logging.Errorf(Services.InstanceOf(db), "WorkflowHandler: unknown handler function %q", handlerName)
			continue
		}
		handler(db, topicID, config)
	}
}

func subforumInList(subforumID int, list string) bool {
	for _, part := range strings.Split(list, ",") {
		id, err := strconv.Atoi(strings.TrimSpace(part))
		if err == nil && id == subforumID {
			return true
		}
	}
	return false
}
