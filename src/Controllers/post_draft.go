package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type PostDraftResponse struct {
	ID          int     `json:"id"`
	DraftID     string  `json:"draft_id"`
	UserID      int     `json:"user_id"`
	CharacterID *int64  `json:"character_id"`
	TopicID     *int64  `json:"topic_id"`
	DateCreated string  `json:"date_created"`
	IsManual    bool    `json:"is_manual"`
	IsPublished bool    `json:"is_published"`
	EntityID    *int64  `json:"entity_id"`
	EntityType  string  `json:"entity_type"`
	Content     *string `json:"content"`
}

type PostDraftListResponse struct {
	ID          int    `json:"id"`
	DraftID     string `json:"draft_id"`
	UserID      int    `json:"user_id"`
	CharacterID *int64 `json:"character_id"`
	TopicID     *int64 `json:"topic_id"`
	DateCreated string `json:"date_created"`
	IsManual    bool   `json:"is_manual"`
	IsPublished bool   `json:"is_published"`
	EntityID    *int64 `json:"entity_id"`
	EntityType  string `json:"entity_type"`
}

type CreatePostDraftRequest struct {
	DraftID     *string `json:"draft_id"`
	CharacterID *int64  `json:"character_id"`
	TopicID     *int64  `json:"topic_id"`
	EntityID    *int64  `json:"entity_id"`
	IsManual    bool    `json:"is_manual"`
	EntityType  *string `json:"entity_type"`
	Content     *string `json:"content"`
}

type UpdatePostDraftRequest struct {
	CharacterID *int64  `json:"character_id"`
	TopicID     *int64  `json:"topic_id"`
	IsManual    *bool   `json:"is_manual"`
	EntityType  *string `json:"entity_type"`
	Content     *string `json:"content"`
}

type EntityDraftResponse struct {
	ID          int             `json:"id"`
	DraftID     string          `json:"draft_id"`
	UserID      int             `json:"user_id"`
	CharacterID *int64          `json:"character_id"`
	TopicID     *int64          `json:"topic_id"`
	DateCreated string          `json:"date_created"`
	IsManual    bool            `json:"is_manual"`
	IsPublished bool            `json:"is_published"`
	EntityID    *int64          `json:"entity_id"`
	EntityType  string          `json:"entity_type"`
	Content     json.RawMessage `json:"content"`
}

func scanDraft(row *sql.Row) (PostDraftResponse, error) {
	var d PostDraftResponse
	var dateCreated []byte
	var characterID sql.NullInt64
	var topicID sql.NullInt64
	var entityID sql.NullInt64
	var content sql.NullString
	err := row.Scan(&d.ID, &d.DraftID, &d.UserID, &characterID, &topicID, &dateCreated, &d.IsManual, &d.IsPublished, &entityID, &d.EntityType, &content)
	if err != nil {
		return d, err
	}
	d.DateCreated = string(dateCreated)
	if characterID.Valid {
		d.CharacterID = &characterID.Int64
	}
	if topicID.Valid {
		d.TopicID = &topicID.Int64
	}
	if entityID.Valid {
		d.EntityID = &entityID.Int64
	}
	if content.Valid {
		d.Content = &content.String
	}
	return d, nil
}

func scanDraftFromRows(rows *sql.Rows) (PostDraftListResponse, error) {
	var d PostDraftListResponse
	var dateCreated []byte
	var characterID sql.NullInt64
	var topicID sql.NullInt64
	var entityID sql.NullInt64
	err := rows.Scan(&d.ID, &d.DraftID, &d.UserID, &characterID, &topicID, &dateCreated, &d.IsManual, &d.IsPublished, &entityID, &d.EntityType)
	if err != nil {
		return d, err
	}
	d.DateCreated = string(dateCreated)
	if characterID.Valid {
		d.CharacterID = &characterID.Int64
	}
	if topicID.Valid {
		d.TopicID = &topicID.Int64
	}
	if entityID.Valid {
		d.EntityID = &entityID.Int64
	}
	return d, nil
}

// maxDraftIDLength is the width of post_drafts.draft_id and posts.from_draft_id.
const maxDraftIDLength = 36

// draftGroupUnpublished is true when no post was created from the draft group
// whose id is bound to both placeholders. Saves that arrive after the post
// (a request already in flight on submit) must not bring the draft back.
const draftGroupUnpublished = `NOT EXISTS (SELECT 1 FROM posts WHERE from_draft_id = ?)
	AND NOT EXISTS (SELECT 1 FROM post_drafts WHERE draft_id = ? AND is_published = 1)`

const draftSelectFields = `id, draft_id, user_id, character_id, topic_id, date_created, is_manual, is_published, entity_id, entity_type, content`
const draftListSelectFields = `id, draft_id, user_id, character_id, topic_id, date_created, is_manual, is_published, entity_id, entity_type`

func scanEntityDraftFromRows(rows *sql.Rows) (EntityDraftResponse, error) {
	var d EntityDraftResponse
	var dateCreated []byte
	var characterID sql.NullInt64
	var topicID sql.NullInt64
	var entityID sql.NullInt64
	var content sql.NullString
	err := rows.Scan(&d.ID, &d.DraftID, &d.UserID, &characterID, &topicID, &dateCreated, &d.IsManual, &d.IsPublished, &entityID, &d.EntityType, &content)
	if err != nil {
		return d, err
	}
	d.DateCreated = string(dateCreated)
	if characterID.Valid {
		d.CharacterID = &characterID.Int64
	}
	if topicID.Valid {
		d.TopicID = &topicID.Int64
	}
	if entityID.Valid {
		d.EntityID = &entityID.Int64
	}
	if content.Valid && content.String != "" {
		d.Content = json.RawMessage(content.String)
	}
	return d, nil
}

// GetLatestPostDraft returns all versions of the latest unpublished draft group for a given topic, owned by the current user.
func GetLatestPostDraft(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	topicID, err := strconv.ParseInt(c.Param("topic_id"), 10, 64)
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid topic ID")
		c.Abort()
		return
	}

	var latestDraftID string
	err = db.QueryRow(
		`SELECT draft_id FROM post_drafts WHERE topic_id = ? AND user_id = ? AND is_published = 0 AND entity_type = 'post' ORDER BY id DESC LIMIT 1`,
		topicID, userID,
	).Scan(&latestDraftID)
	if err != nil {
		c.JSON(http.StatusOK, []PostDraftListResponse{})
		return
	}

	rows, err := db.Query(
		`SELECT `+draftListSelectFields+` FROM post_drafts WHERE draft_id = ? AND user_id = ? ORDER BY id ASC`,
		latestDraftID, userID,
	)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to load draft group: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	var drafts []PostDraftListResponse
	for rows.Next() {
		d, err := scanDraftFromRows(rows)
		if err != nil {
			continue
		}
		drafts = append(drafts, d)
	}
	if drafts == nil {
		drafts = []PostDraftListResponse{}
	}
	c.JSON(http.StatusOK, drafts)
}

// ListPostDrafts returns all draft versions for a given draft_id, owned by the current user.
func ListPostDrafts(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	draftID := c.Param("draft_id")
	rows, err := db.Query(
		`SELECT `+draftListSelectFields+` FROM post_drafts WHERE draft_id = ? AND user_id = ? ORDER BY id ASC`,
		draftID, userID,
	)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to list drafts: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	var drafts []PostDraftListResponse
	for rows.Next() {
		d, err := scanDraftFromRows(rows)
		if err != nil {
			continue
		}
		drafts = append(drafts, d)
	}
	if drafts == nil {
		drafts = []PostDraftListResponse{}
	}
	c.JSON(http.StatusOK, drafts)
}

// GetPostDraft returns a single draft version by its id.
func GetPostDraft(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid draft ID")
		c.Abort()
		return
	}

	d, err := scanDraft(db.QueryRow(`SELECT `+draftSelectFields+` FROM post_drafts WHERE id = ? AND user_id = ?`, id, userID))
	if err != nil {
		Middlewares.Fail(c, http.StatusNotFound, "Draft not found")
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, d)
}

// CreatePostDraft saves a new draft version (auto-save or manual).
func CreatePostDraft(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	var req CreatePostDraftRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	draftID := uuid.New().String()
	if req.DraftID != nil && *req.DraftID != "" {
		draftID = *req.DraftID
	}
	if len(draftID) > maxDraftIDLength {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid draft ID")
		c.Abort()
		return
	}

	entityType := "post"
	if req.EntityType != nil && *req.EntityType != "" {
		entityType = *req.EntityType
	}

	res, err := db.Exec(
		`INSERT INTO post_drafts (draft_id, user_id, character_id, topic_id, is_manual, entity_type, entity_id, content)
		SELECT ?, ?, ?, ?, ?, ?, ?, ? FROM DUAL WHERE `+draftGroupUnpublished,
		draftID, userID, req.CharacterID, req.TopicID, req.IsManual, entityType, req.EntityID, req.Content,
		draftID, draftID,
	)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to create draft: "+err.Error())
		c.Abort()
		return
	}
	if inserted, _ := res.RowsAffected(); inserted == 0 {
		Middlewares.Fail(c, http.StatusConflict, "Draft already published")
		c.Abort()
		return
	}

	newID, _ := res.LastInsertId()
	d, err := scanDraft(db.QueryRow(`SELECT `+draftSelectFields+` FROM post_drafts WHERE id = ?`, newID))
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to fetch created draft")
		c.Abort()
		return
	}
	c.JSON(http.StatusCreated, d)
}

// UpdatePostDraft updates the content or metadata of a draft version.
func UpdatePostDraft(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid draft ID")
		c.Abort()
		return
	}

	var req UpdatePostDraftRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	var draftID string
	var isPublished bool
	err = db.QueryRow(`SELECT draft_id, is_published FROM post_drafts WHERE id = ? AND user_id = ?`, id, userID).Scan(&draftID, &isPublished)
	if err == sql.ErrNoRows {
		Middlewares.Fail(c, http.StatusNotFound, "Draft not found")
		c.Abort()
		return
	}
	if err != nil {
		Services.LogDBError(db, "loading post_drafts row", err)
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to load draft")
		c.Abort()
		return
	}
	if !isPublished {
		if isPublished, err = draftGroupPublished(db, draftID); err != nil {
			Services.LogDBError(db, "checking draft group published", err)
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to load draft")
			c.Abort()
			return
		}
	}
	if isPublished {
		Middlewares.Fail(c, http.StatusConflict, "Draft already published")
		c.Abort()
		return
	}

	var entityType *string
	if req.EntityType != nil && *req.EntityType != "" {
		entityType = req.EntityType
	}
	// The publish condition is repeated here for a post created since the check above.
	if _, err := db.Exec(
		`UPDATE post_drafts SET
			character_id = COALESCE(?, character_id),
			topic_id = COALESCE(?, topic_id),
			is_manual = COALESCE(?, is_manual),
			entity_type = COALESCE(?, entity_type),
			content = COALESCE(?, content)
		WHERE id = ? AND user_id = ? AND is_published = 0
			AND NOT EXISTS (SELECT 1 FROM posts WHERE from_draft_id = ?)`,
		req.CharacterID, req.TopicID, req.IsManual, entityType, req.Content,
		id, userID, draftID,
	); err != nil {
		Services.LogDBError(db, "updating post_drafts", err)
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to update draft")
		c.Abort()
		return
	}

	d, err := scanDraft(db.QueryRow(`SELECT `+draftSelectFields+` FROM post_drafts WHERE id = ? AND user_id = ?`, id, userID))
	if err != nil {
		Middlewares.Fail(c, http.StatusNotFound, "Draft not found")
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, d)
}

// draftGroupPublished reports whether a post was created from the draft group.
func draftGroupPublished(db *sql.DB, draftID string) (bool, error) {
	var published bool
	if err := db.QueryRow(`SELECT NOT (`+draftGroupUnpublished+`)`, draftID, draftID).Scan(&published); err != nil {
		return false, fmt.Errorf("checking draft group %s published: %w", draftID, err)
	}
	return published, nil
}

// DeletePostDraft deletes a single draft version.
func DeletePostDraft(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid draft ID")
		c.Abort()
		return
	}

	res, err := db.Exec(`DELETE FROM post_drafts WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to delete draft: "+err.Error())
		c.Abort()
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		Middlewares.Fail(c, http.StatusNotFound, "Draft not found")
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Draft deleted"})
}

// GetLatestEntityDraft returns all versions of the latest unpublished draft for a given entity type (character, wanted_character).
func GetLatestEntityDraft(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	entityType := c.Param("entity_type")
	if entityType != "character" && entityType != "wanted_character" && entityType != "character_profile" {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid entity type: must be character, wanted_character, or character_profile")
		c.Abort()
		return
	}

	entityIDStr := c.Query("entity_id")

	var latestDraftID string
	var err error
	if entityIDStr != "" {
		err = db.QueryRow(
			`SELECT draft_id FROM post_drafts WHERE entity_type = ? AND entity_id = ? AND user_id = ? AND is_published = 0 ORDER BY id DESC LIMIT 1`,
			entityType, entityIDStr, userID,
		).Scan(&latestDraftID)
	} else {
		err = db.QueryRow(
			`SELECT draft_id FROM post_drafts WHERE entity_type = ? AND user_id = ? AND is_published = 0 ORDER BY id DESC LIMIT 1`,
			entityType, userID,
		).Scan(&latestDraftID)
	}
	if err != nil {
		c.JSON(http.StatusOK, []EntityDraftResponse{})
		return
	}

	rows, err := db.Query(
		`SELECT `+draftSelectFields+` FROM post_drafts WHERE draft_id = ? AND user_id = ? ORDER BY id ASC`,
		latestDraftID, userID,
	)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to load draft group: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	var drafts []EntityDraftResponse
	for rows.Next() {
		d, err := scanEntityDraftFromRows(rows)
		if err != nil {
			continue
		}
		drafts = append(drafts, d)
	}
	if drafts == nil {
		drafts = []EntityDraftResponse{}
	}
	c.JSON(http.StatusOK, drafts)
}

// DeletePostDraftGroup deletes all versions of a draft (by draft_id).
func DeletePostDraftGroup(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		Middlewares.Fail(c, http.StatusUnauthorized, "Unauthorized")
		c.Abort()
		return
	}

	draftID := c.Param("draft_id")
	_, err := db.Exec(`DELETE FROM post_drafts WHERE draft_id = ? AND user_id = ?`, draftID, userID)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to delete draft: "+err.Error())
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Draft deleted"})
}
