package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

type FactionUpdateRequest struct {
	Name             *string                 `json:"name"`
	ParentId         *int                    `json:"parent_id"`
	Level            *int                    `json:"level"`
	Description      *string                 `json:"description"`
	Icon             *string                 `json:"icon"`
	ShowOnProfile    *bool                   `json:"show_on_profile"`
	FactionStatus    *Entities.FactionStatus `json:"faction_status"`
	FreeFormatDateId *int                    `json:"free_format_date_id"`
	// Null clears the order; absent leaves it unchanged.
	CharacterListOrder NullableInt `json:"character_list_order"`
}

// changesMoreThanStatus reports whether the request changes anything besides faction_status.
func (r FactionUpdateRequest) changesMoreThanStatus() bool {
	return r.Name != nil || r.ParentId != nil || r.Level != nil || r.Description != nil || r.Icon != nil ||
		r.ShowOnProfile != nil || r.FreeFormatDateId != nil || r.CharacterListOrder.IsSet
}

func GetFactionChildren(c *gin.Context, db *sql.DB) {
	parentIDStr := c.Param("parent_id")
	includePending := c.Query("include_pending") == "true"

	statuses := []interface{}{Entities.FactionActive}
	if includePending {
		statuses = append(statuses, Entities.FactionPending)
	}
	placeholders := strings.Repeat("?,", len(statuses)-1) + "?"

	var rows *sql.Rows
	var err error

	if parentIDStr == "" || parentIDStr == "0" {
		args := append([]interface{}(nil), statuses...)
		rows, err = db.Query("SELECT id, name, parent_id, level, description, icon, show_on_profile, faction_status FROM factions WHERE parent_id IS NULL AND faction_status IN ("+placeholders+") ORDER BY name", args...)
	} else {
		parentID, convErr := strconv.Atoi(parentIDStr)
		if convErr != nil {
			Middlewares.Fail(c, http.StatusBadRequest, "Invalid parent_id")
			c.Abort()
			return
		}
		args := append([]interface{}{parentID}, statuses...)
		rows, err = db.Query("SELECT id, name, parent_id, level, description, icon, show_on_profile, faction_status FROM factions WHERE parent_id = ? AND faction_status IN ("+placeholders+") ORDER BY name", args...)
	}

	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get factions: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	var factions []Entities.Faction
	for rows.Next() {
		var f Entities.Faction
		if err := rows.Scan(&f.Id, &f.Name, &f.ParentId, &f.Level, &f.Description, &f.Icon, &f.ShowOnProfile, &f.FactionStatus); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to scan faction: "+err.Error())
			c.Abort()
			return
		}
		factions = append(factions, f)
	}

	if factions == nil {
		factions = []Entities.Faction{}
	}

	c.JSON(http.StatusOK, factions)
}

// loadFactionRights loads the caller's faction rights. It answers the request itself on error.
func loadFactionRights(c *gin.Context, db *sql.DB) (Services.EntityRights, bool) {
	rights, err := Services.LoadEntityRights(db, Services.GetUserIdFromContext(c), Services.EntityFaction)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to check permissions: "+err.Error())
		c.Abort()
		return rights, false
	}
	return rights, true
}

// requireFactionRight answers 403 unless allowed. It returns allowed.
func requireFactionRight(c *gin.Context, allowed bool) bool {
	if !allowed {
		failEntityForbidden(c)
	}
	return allowed
}

// GetFactionTree returns every faction for the admin factions page: those who may edit all factions.
func GetFactionTree(c *gin.Context, db *sql.DB) {
	rights, ok := loadFactionRights(c, db)
	if !ok || !requireFactionRight(c, rights.CanAll(Services.ActionEdit)) {
		return
	}
	factions, err := Services.GetFactionTree(db)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get faction tree: "+err.Error())
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, factions)
}

func GetActiveFactionTree(c *gin.Context, db *sql.DB) {
	factions, err := Services.GetActiveFactionTree(db)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get faction tree: "+err.Error())
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, factions)
}

func GetWantedFactionTree(c *gin.Context, db *sql.DB) {
	factions, err := Services.GetWantedFactionTree(db)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get wanted faction tree: "+err.Error())
		c.Abort()
		return
	}
	c.JSON(http.StatusOK, factions)
}

func UpdateFactionById(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid id")
		c.Abort()
		return
	}

	var req FactionUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	rights, ok := loadFactionRights(c, db)
	if !ok || !requireFactionRight(c, canApplyFactionUpdate(rights, id, req)) {
		return
	}

	setClauses := []string{}
	args := []interface{}{}

	if req.Name != nil {
		setClauses = append(setClauses, "name = ?")
		args = append(args, *req.Name)
	}
	if req.ParentId != nil {
		setClauses = append(setClauses, "parent_id = ?")
		args = append(args, *req.ParentId)
	}
	if req.Level != nil {
		setClauses = append(setClauses, "level = ?")
		args = append(args, *req.Level)
	}
	if req.Description != nil {
		setClauses = append(setClauses, "description = ?")
		args = append(args, *req.Description)
	}
	if req.Icon != nil {
		setClauses = append(setClauses, "icon = ?")
		args = append(args, *req.Icon)
	}
	if req.ShowOnProfile != nil {
		setClauses = append(setClauses, "show_on_profile = ?")
		args = append(args, *req.ShowOnProfile)
	}
	if req.FactionStatus != nil {
		setClauses = append(setClauses, "faction_status = ?")
		args = append(args, *req.FactionStatus)
	}
	if req.FreeFormatDateId != nil {
		setClauses = append(setClauses, "free_format_date_id = ?")
		args = append(args, *req.FreeFormatDateId)
	}
	if req.CharacterListOrder.IsSet {
		setClauses = append(setClauses, "character_list_order = ?")
		args = append(args, req.CharacterListOrder.Value)
	}

	if len(setClauses) == 0 {
		c.JSON(http.StatusOK, gin.H{"message": "Faction updated"})
		return
	}

	args = append(args, id)
	query := "UPDATE factions SET " + strings.Join(setClauses, ", ") + " WHERE id = ?"
	res, err := db.Exec(query, args...)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to update faction: "+err.Error())
		c.Abort()
		return
	}

	rows, _ := res.RowsAffected()
	if rows == 0 {
		Middlewares.Fail(c, http.StatusNotFound, "Faction not found")
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Faction updated"})
}

// canApplyFactionUpdate: a status change needs approve, any other change needs edit.
func canApplyFactionUpdate(rights Services.EntityRights, id int, req FactionUpdateRequest) bool {
	if req.FactionStatus != nil && !rights.Can(Services.ActionApprove, id, 0) {
		return false
	}
	return !req.changesMoreThanStatus() || rights.Can(Services.ActionEdit, id, 0)
}

func CreateFaction(c *gin.Context, db *sql.DB) {
	rights, ok := loadFactionRights(c, db)
	if !ok || !requireFactionRight(c, rights.Can(Services.ActionCreate, 0, 0)) {
		return
	}
	var req Entities.Faction
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	id, err := Services.CreateFaction(req, db)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to create faction: "+err.Error())
		c.Abort()
		return
	}

	req.Id = int(id)
	c.JSON(http.StatusOK, req)
}

type CreatePendingFactionRequest struct {
	Name string `json:"name" binding:"required"`
}

func CreatePendingFaction(c *gin.Context, db *sql.DB) {
	var req CreatePendingFactionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return
	}

	var existingId int
	err := db.QueryRow("SELECT id FROM factions WHERE LOWER(name) = LOWER(?)", req.Name).Scan(&existingId)
	if err == nil {
		Middlewares.Fail(c, http.StatusConflict, "A faction with this name already exists")
		c.Abort()
		return
	}
	if err != sql.ErrNoRows {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to check faction name: "+err.Error())
		c.Abort()
		return
	}

	res, err := db.Exec(
		"INSERT INTO factions (name, faction_status, level, show_on_profile) VALUES (?, ?, 0, false)",
		req.Name, Entities.FactionPending,
	)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to create faction: "+err.Error())
		c.Abort()
		return
	}

	id, _ := res.LastInsertId()
	c.JSON(http.StatusOK, gin.H{"id": id, "name": req.Name, "faction_status": Entities.FactionPending})
}

func DeleteFaction(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid id")
		c.Abort()
		return
	}

	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM factions WHERE id = ?)", id).Scan(&exists); err != nil || !exists {
		Middlewares.Fail(c, http.StatusNotFound, "Faction not found")
		c.Abort()
		return
	}
	rights, ok := loadFactionRights(c, db)
	if !ok || !requireFactionRight(c, rights.Can(Services.ActionDelete, id, 0)) {
		return
	}

	var childCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM factions WHERE parent_id = ?", id).Scan(&childCount); err != nil || childCount > 0 {
		Middlewares.Fail(c, http.StatusConflict, "Cannot delete a faction that has children")
		c.Abort()
		return
	}

	var characterCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM character_faction WHERE faction_id = ?", id).Scan(&characterCount); err != nil || characterCount > 0 {
		Middlewares.Fail(c, http.StatusConflict, "Cannot delete a faction that has characters")
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to start transaction")
		c.Abort()
		return
	}
	defer tx.Rollback()

	for _, table := range []string{"character_faction", "character_claim_faction", "wanted_character_faction"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE faction_id = ?", id); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to remove faction references: "+err.Error())
			c.Abort()
			return
		}
	}

	if _, err := tx.Exec("DELETE FROM factions WHERE id = ?", id); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to delete faction: "+err.Error())
		c.Abort()
		return
	}
	if err := Services.DeleteEntityGrantsOf(tx, Services.EntityFaction, id); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, err.Error())
		c.Abort()
		return
	}
	if err := Services.DeleteSubjectGrants(tx, Services.SubjectFaction, id); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, err.Error())
		c.Abort()
		return
	}

	if err := tx.Commit(); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to commit transaction")
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Faction deleted"})
}

func GetPendingFactions(c *gin.Context, db *sql.DB) {
	rights, ok := loadFactionRights(c, db)
	if !ok || !requireFactionRight(c, rights.CanAll(Services.ActionApprove)) {
		return
	}
	rows, err := db.Query("SELECT id, name, parent_id, level, description, icon, show_on_profile, faction_status FROM factions WHERE faction_status = ? ORDER BY name", Entities.FactionPending)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to get pending factions: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	var factions []Entities.Faction
	for rows.Next() {
		var f Entities.Faction
		if err := rows.Scan(&f.Id, &f.Name, &f.ParentId, &f.Level, &f.Description, &f.Icon, &f.ShowOnProfile, &f.FactionStatus); err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to scan faction: "+err.Error())
			c.Abort()
			return
		}
		factions = append(factions, f)
	}

	if factions == nil {
		factions = []Entities.Faction{}
	}

	c.JSON(http.StatusOK, factions)
}
