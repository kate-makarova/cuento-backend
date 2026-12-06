package EventHandlers

import (
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
)

type WorkflowHandlerFunc func(db *sql.DB, topicID int64, config json.RawMessage)

var workflowHandlers = map[string]WorkflowHandlerFunc{
	"MoveTopic": moveTopicHandler,
}

func moveTopicHandler(db *sql.DB, topicID int64, config json.RawMessage) {
	var cfg struct {
		TargetSubforumID int `json:"target_subforum_id"`
	}
	if err := json.Unmarshal(config, &cfg); err != nil || cfg.TargetSubforumID == 0 {
		Logging.Errorf(Services.InstanceOf(db), "MoveTopic workflow: invalid config: %v", err)
		return
	}

	if err := Services.MoveTopics(db, []int{int(topicID)}, cfg.TargetSubforumID); err != nil {
		Logging.Errorf(Services.InstanceOf(db), "MoveTopic workflow: failed to move topic %d: %v", topicID, err)
	}
}
