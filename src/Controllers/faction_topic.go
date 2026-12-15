package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

type FactionTopicLinkRequest struct {
	TopicId int64 `json:"topic_id" binding:"required,gt=0"`
}

var factionTopicErrors = []struct {
	err    error
	status int
	key    string
}{
	{Services.ErrFactionNotFound, http.StatusNotFound, "chronology.error.faction_not_found"},
	{Services.ErrFactionTopicNotFound, http.StatusNotFound, "faction_topic.error.not_found"},
	{Services.ErrFactionTopicType, http.StatusBadRequest, "faction_topic.error.type"},
	{Services.ErrFactionTopicForbidden, http.StatusForbidden, "faction_topic.error.forbidden"},
}

// failFactionTopic answers a service error with its status and localized message, or 500.
func failFactionTopic(c *gin.Context, err error, action string) {
	localizer := Services.GetUserLocaleFromContext(c).Localizer()
	for _, e := range factionTopicErrors {
		if errors.Is(err, e.err) {
			Middlewares.Fail(c, e.status, Services.T(localizer, e.key))
			c.Abort()
			return
		}
	}
	Middlewares.Fail(c, http.StatusInternalServerError, action+": "+err.Error())
	c.Abort()
}

// ListFactionTopics returns a page of the general and lore topics linked to a faction that the
// caller can read. Pending and inactive factions answer 404 unless the caller manages them.
func ListFactionTopics(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "faction_id")
	if !ok {
		return
	}
	_, manager, ok := loadFactionViewer(c, db, id)
	if !ok {
		return
	}
	if err := Services.CheckFactionVisible(id, manager, db); err != nil {
		failFactionTopic(c, err, "Failed to load faction")
		return
	}
	items, hasMore, err := Services.ListFactionTopics(id, Services.GetUserIdFromContext(c), pageQuery(c), db)
	if err != nil {
		failFactionTopic(c, err, "Failed to list faction topics")
		return
	}
	c.JSON(http.StatusOK, gin.H{"topics": items, "has_more": hasMore})
}

// GetFactionTopicCandidates returns topics the caller may link to a faction they can edit.
func GetFactionTopicCandidates(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "faction_id")
	if !ok {
		return
	}
	if _, ok := requireEntityAction(c, db, Services.EntityFaction, id, Services.ActionEdit); !ok {
		return
	}
	items, err := Services.SearchFactionTopicCandidates(id, Services.GetUserIdFromContext(c), c.Param("term"), db)
	if err != nil {
		failFactionTopic(c, err, "Failed to search topics")
		return
	}
	c.JSON(http.StatusOK, items)
}

// LinkFactionTopic links a general or lore topic to a faction the caller can edit.
func LinkFactionTopic(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "faction_id")
	if !ok {
		return
	}
	var req FactionTopicLinkRequest
	if !bindJSON(c, &req) {
		return
	}
	if _, ok := requireEntityAction(c, db, Services.EntityFaction, id, Services.ActionEdit); !ok {
		return
	}
	if err := Services.LinkFactionTopic(id, req.TopicId, Services.GetUserIdFromContext(c), db); err != nil {
		failFactionTopic(c, err, "Failed to link topic")
		return
	}
	c.JSON(http.StatusOK, gin.H{"faction_id": id, "topic_id": req.TopicId})
}

// UnlinkFactionTopic removes a topic from a faction the caller can edit.
func UnlinkFactionTopic(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "faction_id")
	if !ok {
		return
	}
	topicID, err := strconv.ParseInt(c.Param("topic_id"), 10, 64)
	if err != nil || topicID <= 0 {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid topic_id")
		c.Abort()
		return
	}
	if _, ok := requireEntityAction(c, db, Services.EntityFaction, id, Services.ActionEdit); !ok {
		return
	}
	if err := Services.UnlinkFactionTopic(id, topicID, db); err != nil {
		failFactionTopic(c, err, "Failed to unlink topic")
		return
	}
	c.JSON(http.StatusOK, gin.H{"faction_id": id, "topic_id": topicID})
}
