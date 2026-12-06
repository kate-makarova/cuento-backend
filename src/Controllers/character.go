package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type CreateCharacterRequest struct {
	SubforumID    int                    `json:"subforum_id" binding:"required"`
	Name          string                 `json:"name" binding:"required"`
	Avatar        *string                `json:"avatar"`
	CustomFields  map[string]interface{} `json:"custom_fields"`
	FactionIDs    []Entities.Faction     `json:"factions"`
	ClaimId       *int                   `json:"claim_id"`
	ClaimType     string                 `json:"claim_type"`
	BlockSettings map[string]string      `json:"block_settings"`
}

type UpdateCharacterRequest struct {
	Name          string                 `json:"name" binding:"required"`
	Avatar        *string                `json:"avatar"`
	CustomFields  map[string]interface{} `json:"custom_fields"`
	FactionIDs    []Entities.Faction     `json:"factions"`
	ClaimId       *int                   `json:"claim_id"`
	ClaimType     string                 `json:"claim_type"`
	BlockSettings map[string]string      `json:"block_settings"`
}

func attachPendingClaimRecord(tx *sql.Tx, claimId int, userId int, characterId int64) error {
	var standaloneRecordId int
	err := tx.QueryRow("SELECT id FROM claim_record WHERE claim_id = ? AND user_id = ? AND character_id IS NULL", claimId, userId).Scan(&standaloneRecordId)
	if err == nil {
		if _, err := tx.Exec("UPDATE claim_record SET claim_expiration_date = DATE_SUB(NOW(), INTERVAL 1 MINUTE) WHERE id = ?", standaloneRecordId); err != nil {
			return fmt.Errorf("failed to expire standalone claim record: %w", err)
		}
	} else if err != sql.ErrNoRows {
		return fmt.Errorf("failed to check standalone claim record: %w", err)
	}

	res, err := tx.Exec(
		"INSERT INTO claim_record (claim_id, user_id, is_guest, claim_date, claim_expiration_date, character_id, claim_created_with_character_sheet) VALUES (?, ?, false, NOW(), NULL, ?, true)",
		claimId, userId, characterId,
	)
	if err != nil {
		return fmt.Errorf("failed to create claim record: %w", err)
	}
	newClaimRecordId, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get new claim record ID: %w", err)
	}
	if _, err := tx.Exec("UPDATE character_claim SET claim_record_id = ? WHERE id = ?", newClaimRecordId, claimId); err != nil {
		return fmt.Errorf("failed to update character claim: %w", err)
	}
	if _, err := tx.Exec("UPDATE wanted_character_base SET is_claimed = true WHERE character_claim_id = ?", claimId); err != nil {
		return fmt.Errorf("failed to mark wanted character as claimed: %w", err)
	}
	return nil
}

func GetCharacter(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid Id"})
		c.Abort()
		return
	}

	entity, err := Services.GetEntity(int64(id), "character", db)
	if err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character: " + err.Error()})
		}
		c.Abort()
		return
	}

	if character, ok := entity.(*Entities.Character); ok {
		var topicStatus Entities.TopicStatus
		if err := db.QueryRow("SELECT status FROM topics WHERE id = ?", character.TopicId).Scan(&topicStatus); err == nil && topicStatus == Entities.DeletedTopic {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
			c.Abort()
			return
		}

		currentUserID := Services.GetUserIdFromContext(c)
		var subforumID int
		if err := db.QueryRow("SELECT subforum_id FROM topics WHERE id = ?", character.TopicId).Scan(&subforumID); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: fmt.Sprintf("Failed to load subforum of character %d: %s", character.Id, err.Error())})
			c.Abort()
			return
		}
		if hasPerm, err := Services.HasPermission(currentUserID, fmt.Sprintf("subforum_read:%d", subforumID), db); err != nil || !hasPerm {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
			c.Abort()
			return
		}

		// Fetch episodes for this character
		query := `
			SELECT e.id, e.name, e.topic_id, t.date_last_post, u.username as last_post_author_username
			FROM episode_base e
			JOIN episode_character ec ON e.id = ec.episode_id
			JOIN topics t ON e.topic_id = t.id
			LEFT JOIN users u ON t.last_post_author_user_id = u.id
			WHERE ec.character_id = ? AND t.status != ?
			ORDER BY t.date_last_post DESC
		`
		rows, err := db.Query(query, character.Id, Entities.DeletedTopic)
		if err == nil {
			defer rows.Close()
			var episodes []Entities.EpisodeListItem
			for rows.Next() {
				var ep Entities.EpisodeListItem
				if err := rows.Scan(&ep.Id, &ep.Name, &ep.TopicId, &ep.DateLastPost, &ep.LastPostAuthorUsername); err == nil {
					if ep.DateLastPost != nil {
						s := Services.LocalizeTime(c, *ep.DateLastPost)
						ep.DateLastPostLocalized = &s
					}
					// Fetch all characters for this episode
					charRows, err := db.Query(`
						SELECT cb.id, cb.name
						FROM character_base cb
						JOIN episode_character ec ON cb.id = ec.character_id
						WHERE ec.episode_id = ?`, ep.Id)
					if err == nil {
						var characters []*Entities.ShortCharacter
						for charRows.Next() {
							var char Entities.ShortCharacter
							if err := charRows.Scan(&char.Id, &char.Name); err == nil {
								characters = append(characters, &char)
							}
						}
						ep.Characters = characters
						charRows.Close()
					}
					episodes = append(episodes, ep)
				}
			}
			character.Episodes = episodes
		}

		// Fetch factions
		character.Factions, _ = Services.GetFactionTreeByCharacter(character.Id, db)

		// Check CanEdit
		canEdit := false
		if currentUserID != 0 {
			// Check for "Edit others' topic" permission
			permission := fmt.Sprintf("subforum_edit_others_topic:%d", subforumID)
			if hasPerm, err := Services.HasPermission(currentUserID, permission, db); err == nil && hasPerm {
				canEdit = true
			} else {
				// Check if user is the author of the topic
				var authorUserID int
				err = db.QueryRow("SELECT author_user_id FROM topics WHERE id = ?", character.TopicId).Scan(&authorUserID)
				if err == nil && currentUserID == authorUserID {
					// Check for "Edit own topic" permission
					permission = fmt.Sprintf("subforum_edit_own_topic:%d", subforumID)
					if hasPerm, err := Services.HasPermission(currentUserID, permission, db); err == nil && hasPerm {
						canEdit = true
					}
				}
			}
		}
		character.CanEdit = &canEdit

		var cr Entities.ClaimRecord
		err = db.QueryRow(`
			SELECT id, claim_id, user_id, guest_hash, is_guest, claim_date, claim_expiration_date, character_id, claim_created_with_character_sheet
			FROM claim_record
			WHERE character_id = ?
			ORDER BY claim_date DESC
			LIMIT 1
		`, character.Id).Scan(&cr.Id, &cr.ClaimId, &cr.UserId, &cr.GuestHash, &cr.IsGuest, &cr.ClaimDate, &cr.ClaimExpirationDate, &cr.CharacterId, &cr.ClaimCreatedWithCharacterSheet)
		if err == nil {
			if cr.ClaimExpirationDate != nil {
				s := Services.LocalizeTime(c, *cr.ClaimExpirationDate)
				cr.ClaimExpirationDateLocalized = &s
			}
			character.ClaimRecord = &cr
		}

		character.UserInfo = fetchUserInfo(character.UserId, db, Services.GetUserLocaleFromContext(c))

		c.JSON(http.StatusOK, character)
		return
	}

	c.JSON(http.StatusOK, entity)
}

func CreateCharacter(c *gin.Context, db *sql.DB) {
	var req CreateCharacterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusUnauthorized, Message: "Unauthorized"})
		c.Abort()
		return
	}

	if hasPerm, err := Services.HasPermission(userID, fmt.Sprintf("subforum_create_character_topic:%d", req.SubforumID), db); err != nil || !hasPerm {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusForbidden, Message: "You don't have permission to create characters in this subforum"})
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	// Insert Topic (without first post)
	res, err := tx.Exec("INSERT INTO topics (subforum_id, name, author_user_id, date_created, date_last_post, status, type, post_number, last_post_author_user_id) VALUES (?, ?, ?, NOW(), NOW(), 0, ?, 0, ?)",
		req.SubforumID, req.Name, userID, Entities.CharacterSheetTopic, userID)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to insert topic: " + err.Error()})
		c.Abort()
		return
	}
	topicID, err := res.LastInsertId()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get topic ID"})
		c.Abort()
		return
	}

	// Convert CustomFields to the expected type
	cfMap := make(map[string]Entities.CustomFieldValue)
	for k, v := range req.CustomFields {
		cfMap[k] = Entities.CustomFieldValue{Content: v}
	}

	character := Entities.Character{
		UserId:          userID,
		TopicId:         int(topicID),
		Name:            req.Name,
		Avatar:          req.Avatar,
		CharacterStatus: Entities.PendingCharacter,
		CustomFields: Entities.CustomFieldEntity{
			CustomFields: cfMap,
		},
	}

	createdEntity, characterID, err := Services.CreateEntity("character", &character, tx)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to create character: " + err.Error()})
		c.Abort()
		return
	}

	if len(req.BlockSettings) > 0 {
		if err := Services.SaveEntityBlockSettings(characterID, "character", req.BlockSettings, tx); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to save block settings: " + err.Error()})
			c.Abort()
			return
		}
	}

	// Handle factions
	for _, faction := range req.FactionIDs {
		var factionID int

		// If faction ID is negative, create a new faction
		if faction.Id < 0 {
			newFactionID, err := Services.CreateFaction(faction, tx)
			if err != nil {
				_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to create faction: " + err.Error()})
				c.Abort()
				return
			}
			factionID = int(newFactionID)
		} else {
			factionID = faction.Id
		}

		// Add faction to character
		if err := Services.AddFactionCharacter(factionID, int(characterID), tx); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to add faction to character: " + err.Error()})
			c.Abort()
			return
		}
	}

	if req.ClaimId != nil && req.ClaimType != "" {
		claimId := *req.ClaimId

		if req.ClaimType == "wanted_character" {
			var characterClaimId *int
			if err := tx.QueryRow("SELECT character_claim_id FROM wanted_character_base WHERE id = ?", claimId).Scan(&characterClaimId); err != nil || characterClaimId == nil {
				_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Failed to resolve wanted character claim"})
				c.Abort()
				return
			}
			claimId = *characterClaimId
		}

		if err := attachPendingClaimRecord(tx, claimId, userID, characterID); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: err.Error()})
			c.Abort()
			return
		}
	}

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	// Emit CharacterCreated event
	Events.Publish(db, Events.CharacterCreated, Events.CharacterCreatedEvent{
		CharacterID:  characterID,
		SubforumID:   req.SubforumID,
		TopicID:      topicID,
		TopicName:    req.Name,
		AuthorUserID: userID,
	})

	c.JSON(http.StatusCreated, createdEntity)
}

func PreviewCharacter(c *gin.Context, db *sql.DB) {
	var req CreateCharacterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	cfMap := make(map[string]Entities.CustomFieldValue)
	for k, v := range req.CustomFields {
		var rawContent interface{}
		if m, ok := v.(map[string]interface{}); ok {
			rawContent = m["content"]
		} else {
			rawContent = v
		}
		cfMap[k] = Entities.CustomFieldValue{Content: rawContent}
	}

	fieldConfig, _ := Services.GetFieldConfig("character", db)
	for _, conf := range fieldConfig {
		if conf.FieldType == "text" {
			if val, ok := cfMap[conf.MachineFieldName]; ok {
				if s, ok := val.Content.(string); ok {
					val.ContentHtml = Services.ParseBBCode(s)
					cfMap[conf.MachineFieldName] = val
				}
			}
		}
	}

	character := Entities.Character{
		Name:   req.Name,
		Avatar: req.Avatar,
		CustomFields: Entities.CustomFieldEntity{
			CustomFields: cfMap,
			FieldConfig:  fieldConfig,
		},
		Factions: req.FactionIDs,
	}

	c.JSON(http.StatusOK, character)
}

func UploadCharacterAvatar(c *gin.Context, db *sql.DB) {
	characterID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusUnauthorized, Message: "Unauthorized"})
		c.Abort()
		return
	}

	var authorUserID, subforumID int
	if err := db.QueryRow(
		"SELECT t.author_user_id, t.subforum_id FROM character_base c JOIN topics t ON c.topic_id = t.id WHERE c.id = ?",
		characterID,
	).Scan(&authorUserID, &subforumID); err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to fetch character"})
		}
		c.Abort()
		return
	}

	canEdit := false
	if userID == authorUserID {
		perm := fmt.Sprintf("subforum_edit_own_topic:%d", subforumID)
		if ok, _ := Services.HasPermission(userID, perm, db); ok {
			canEdit = true
		}
	} else {
		perm := fmt.Sprintf("subforum_edit_others_topic:%d", subforumID)
		if ok, _ := Services.HasPermission(userID, perm, db); ok {
			canEdit = true
		}
	}
	if !canEdit {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusForbidden, Message: "You do not have permission to edit this character"})
		c.Abort()
		return
	}

	file, _, err := c.Request.FormFile("avatar")
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "avatar file is required"})
		c.Abort()
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to read uploaded file"})
		c.Abort()
		return
	}

	avatarURL, err := Services.SaveCharacterAvatar(data, characterID, db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: err.Error()})
		c.Abort()
		return
	}

	if _, err := Services.PatchEntity(int64(characterID), "character", map[string]interface{}{"avatar": avatarURL}, db); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to save avatar"})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{"avatar": avatarURL})
}

func UpdateCharacter(c *gin.Context, db *sql.DB) {
	characterID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	var req UpdateCharacterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusUnauthorized, Message: "Unauthorized"})
		c.Abort()
		return
	}

	// 1. Fetch character and topic details to check ownership and subforum
	var topicID int
	var authorUserID int
	var subforumID int
	query := `
		SELECT c.topic_id, t.author_user_id, t.subforum_id 
		FROM character_base c 
		JOIN topics t ON c.topic_id = t.id 
		WHERE c.id = ?
	`
	err = db.QueryRow(query, characterID).Scan(&topicID, &authorUserID, &subforumID)
	if err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to fetch character details: " + err.Error()})
		}
		c.Abort()
		return
	}

	// 2. Check permissions
	canEdit := false
	if userID == authorUserID {
		// Check for "Edit own topic" permission
		permission := fmt.Sprintf("subforum_edit_own_topic:%d", subforumID)
		if hasPerm, err := Services.HasPermission(userID, permission, db); err == nil && hasPerm {
			canEdit = true
		}
	} else {
		// Check for "Edit others' topic" permission
		permission := fmt.Sprintf("subforum_edit_others_topic:%d", subforumID)
		if hasPerm, err := Services.HasPermission(userID, permission, db); err == nil && hasPerm {
			canEdit = true
		}
	}

	if !canEdit {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusForbidden, Message: "You do not have permission to edit this character"})
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	// 3. Update Topic Name
	_, err = tx.Exec("UPDATE topics SET name = ? WHERE id = ?", req.Name, topicID)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to update topic name: " + err.Error()})
		c.Abort()
		return
	}

	// 4. Update Character Entity
	updates := map[string]interface{}{
		"name":          req.Name,
		"avatar":        req.Avatar,
		"custom_fields": req.CustomFields,
	}
	if req.BlockSettings != nil {
		updates["block_settings"] = req.BlockSettings
	}
	_, err = Services.PatchEntity(int64(characterID), "character", updates, tx)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to update character entity: " + err.Error()})
		c.Abort()
		return
	}

	// 5. Update Character-Faction Relations
	// Wipe old relations
	_, err = tx.Exec("DELETE FROM character_faction WHERE character_id = ?", characterID)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to clear old faction relations: " + err.Error()})
		c.Abort()
		return
	}

	// Insert new relations
	for _, faction := range req.FactionIDs {
		var factionID int
		if faction.Id < 0 {
			newFactionID, err := Services.CreateFaction(faction, tx)
			if err != nil {
				_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to create faction: " + err.Error()})
				c.Abort()
				return
			}
			factionID = int(newFactionID)
		} else {
			factionID = faction.Id
		}

		if err := Services.AddFactionCharacter(factionID, characterID, tx); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to add faction to character: " + err.Error()})
			c.Abort()
			return
		}
	}

	if req.ClaimId != nil {
		newClaimId := *req.ClaimId

		if newClaimId != -1 && req.ClaimType == "wanted_character" {
			var characterClaimId *int
			if err := tx.QueryRow("SELECT character_claim_id FROM wanted_character_base WHERE id = ?", newClaimId).Scan(&characterClaimId); err != nil || characterClaimId == nil {
				_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Failed to resolve wanted character claim"})
				c.Abort()
				return
			}
			newClaimId = *characterClaimId
		}

		var existingRecordId int
		var existingClaimId int
		err := tx.QueryRow("SELECT id, claim_id FROM claim_record WHERE character_id = ? AND user_id = ?", characterID, userID).Scan(&existingRecordId, &existingClaimId)
		if err == nil {
			if newClaimId == -1 || existingClaimId != newClaimId {
				if _, err := tx.Exec("UPDATE claim_record SET claim_expiration_date = DATE_SUB(NOW(), INTERVAL 1 MINUTE) WHERE id = ?", existingRecordId); err != nil {
					_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to expire claim record: " + err.Error()})
					c.Abort()
					return
				}
				if newClaimId != -1 {
					if _, err := tx.Exec(
						"INSERT INTO claim_record (claim_id, user_id, is_guest, claim_date, claim_expiration_date, character_id, claim_created_with_character_sheet) VALUES (?, ?, false, NOW(), NULL, ?, true)",
						newClaimId, userID, characterID,
					); err != nil {
						_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to create claim record: " + err.Error()})
						c.Abort()
						return
					}
				}
			}
		} else if err == sql.ErrNoRows && newClaimId != -1 {
			if _, err := tx.Exec(
				"INSERT INTO claim_record (claim_id, user_id, is_guest, claim_date, claim_expiration_date, character_id, claim_created_with_character_sheet) VALUES (?, ?, false, NOW(), NULL, ?, true)",
				newClaimId, userID, characterID,
			); err != nil {
				_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to create claim record: " + err.Error()})
				c.Abort()
				return
			}
		} else if err != nil && err != sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to check claim record: " + err.Error()})
			c.Abort()
			return
		}
	}

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	if _, err := db.Exec(
		"UPDATE subforums SET last_post_topic_name = ? WHERE last_post_topic_id = ?",
		req.Name, topicID,
	); err != nil {
		Services.LogDBError(db, "updating subforums", err)
	}

	// 6. Fetch updated character and return
	updatedCharacter, err := Services.GetEntity(int64(characterID), "character", db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to fetch updated character: " + err.Error()})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, updatedCharacter)
}

func PatchCharacter(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid Id"})
		c.Abort()
		return
	}

	var jsonMap map[string]interface{}
	if err := c.ShouldBindJSON(&jsonMap); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	updatedEntity, err := Services.PatchEntity(int64(id), "character", jsonMap, db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to patch character: " + err.Error()})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, updatedEntity)
}

func GetCharacterList(c *gin.Context, db *sql.DB) {
	// 1. Get the faction tree
	factions, err := Services.GetCharacterListFactionTree(db, Services.GetUseCharacterListOrder(db))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get faction tree: " + err.Error()})
		c.Abort()
		return
	}

	// 2. Create a map for easy access to factions by ID
	factionMap := make(map[int]*Entities.Faction)
	for i := range factions {
		factions[i].Characters = []Entities.CharacterListItem{}
		factionMap[factions[i].Id] = &factions[i]
	}

	// 3. Fetch active characters with their deepest faction
	charQuery := `
		WITH RankedFactions AS (
			SELECT
				c.id,
				c.name,
				c.avatar,
				f.id AS faction_id,
				ROW_NUMBER() OVER(PARTITION BY c.id ORDER BY f.level DESC) AS rn
			FROM character_base c
			JOIN character_faction cf ON c.id = cf.character_id
			JOIN factions f ON cf.faction_id = f.id
			JOIN topics t ON t.id = c.topic_id AND t.status != ?
			WHERE c.character_status = 0
		)
		SELECT id, name, avatar, faction_id FROM RankedFactions WHERE rn = 1 ORDER BY name
	`
	charRows, err := db.Query(charQuery, Entities.DeletedTopic)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get characters: " + err.Error()})
		c.Abort()
		return
	}
	defer charRows.Close()

	for charRows.Next() {
		var item Entities.CharacterListItem
		var factionID int
		if err := charRows.Scan(&item.Id, &item.Name, &item.Avatar, &factionID); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to scan character: " + err.Error()})
			c.Abort()
			return
		}
		item.IsClaim = false
		item.WantedCharacterId = nil
		if faction, ok := factionMap[factionID]; ok {
			faction.Characters = append(faction.Characters, item)
		}
	}

	// 4. Collect current user identity for pending faction exception
	userID := Services.GetUserIdFromContext(c)
	guestHashes := make([]string, 3)
	for i := 1; i <= 3; i++ {
		if hash, err := c.Cookie(fmt.Sprintf("claim_hash_%d", i)); err == nil {
			guestHashes[i-1] = hash
		}
	}

	// 5. Fetch character claims with their deepest faction and associated wanted character.
	//    Pending factions are included only when the claim belongs to the current user.
	claimQuery := `
		WITH RankedFactions AS (
			SELECT
				cc.id,
				cc.name,
				cc.show_only_with_active_claim,
				cc.claim_record_id,
				f.id AS faction_id,
				f.name AS faction_name,
				f.faction_status,
				ROW_NUMBER() OVER(PARTITION BY cc.id ORDER BY f.level DESC) AS rn
			FROM character_claim cc
			JOIN character_claim_faction ccf ON cc.id = ccf.character_claim_id
			JOIN factions f ON ccf.faction_id = f.id
			LEFT JOIN claim_record cr ON cr.id = cc.claim_record_id
			WHERE cc.is_claimed IS NOT TRUE
			  AND (f.faction_status != 2
			       OR (? > 0 AND cr.user_id = ?)
			       OR (cr.guest_hash IS NOT NULL AND cr.guest_hash != '' AND cr.guest_hash IN (?, ?, ?)))
		)
		SELECT r.id, r.name, r.faction_id, r.faction_name, r.faction_status, wc.topic_id AS wanted_character_id,
		       cr.id AS claim_record_id, cr.user_id AS claim_author_id, u.username AS claim_author_username, cr.guest_hash AS claim_guest_hash, cr.claim_expiration_date
		FROM RankedFactions r
		LEFT JOIN (
			SELECT character_claim_id,
			       MIN(id) AS id,
			       MIN(wanted_character_status) AS wanted_character_status,
			       MIN(CASE WHEN wanted_character_status = 0 THEN topic_id END) AS topic_id
			FROM wanted_character_base
			GROUP BY character_claim_id
		) wc ON wc.character_claim_id = r.id
		LEFT JOIN claim_record cr ON cr.claim_id = r.id
		    AND cr.id = (SELECT MAX(sub.id) FROM claim_record sub WHERE sub.claim_id = r.id AND (sub.claim_expiration_date IS NULL OR sub.claim_expiration_date > NOW()))
		LEFT JOIN users u ON u.id = cr.user_id
		LEFT JOIN character_base cb ON cb.id = cr.character_id
		WHERE r.rn = 1
		  AND (wc.id IS NULL OR (wc.wanted_character_status = 0 AND EXISTS (
		      SELECT 1 FROM wanted_character_base wcb2
		      JOIN topics t_wc ON t_wc.id = wcb2.topic_id AND t_wc.status != ?
		      WHERE wcb2.character_claim_id = r.id AND wcb2.wanted_character_status = 0
		  )))
		  AND (r.show_only_with_active_claim = false OR cr.id IS NOT NULL)
		  AND (cr.character_id IS NULL OR cb.character_status = 2)
		ORDER BY r.name
	`
	claimRows, err := db.Query(claimQuery, userID, userID, guestHashes[0], guestHashes[1], guestHashes[2], Entities.DeletedTopic)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character claims: " + err.Error()})
		c.Abort()
		return
	}
	defer claimRows.Close()

	for claimRows.Next() {
		var item Entities.CharacterListItem
		var factionID int
		var factionName string
		var factionStatus Entities.FactionStatus
		var claimExpirationDate *time.Time
		if err := claimRows.Scan(&item.Id, &item.Name, &factionID, &factionName, &factionStatus, &item.WantedCharacterId, &item.ClaimRecordId, &item.ClaimAuthorId, &item.ClaimAuthorUsername, &item.ClaimGuestHash, &claimExpirationDate); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to scan character claim: " + err.Error()})
			c.Abort()
			return
		}
		item.IsClaim = true
		if claimExpirationDate != nil {
			item.ClaimExpirationDate = Services.LocalizeTime(c, *claimExpirationDate)
		}
		if _, ok := factionMap[factionID]; !ok {
			// Pending faction only visible to the current user — add it on-the-fly
			factions = append(factions, Entities.Faction{
				Id:            factionID,
				Name:          factionName,
				FactionStatus: factionStatus,
				Characters:    []Entities.CharacterListItem{},
			})
			factionMap[factionID] = &factions[len(factions)-1]
		}
		factionMap[factionID].Characters = append(factionMap[factionID].Characters, item)
	}

	noFaction := Entities.Faction{Id: 0, Name: "No Faction", Characters: []Entities.CharacterListItem{}}

	// Characters with no faction
	noFactionCharRows, err := db.Query(`
		SELECT id, name FROM character_base
		WHERE character_status = 0
		AND id NOT IN (SELECT character_id FROM character_faction)
		ORDER BY name
	`)
	if err == nil {
		defer noFactionCharRows.Close()
		for noFactionCharRows.Next() {
			var item Entities.CharacterListItem
			if err := noFactionCharRows.Scan(&item.Id, &item.Name); err == nil {
				item.IsClaim = false
				noFaction.Characters = append(noFaction.Characters, item)
			}
		}
	}

	// Claims with no faction
	noFactionClaimRows, err := db.Query(`
		SELECT cc.id, cc.name, wc.topic_id
		FROM character_claim cc
		LEFT JOIN (
			SELECT character_claim_id,
			       MIN(id) AS id,
			       MIN(wanted_character_status) AS wanted_character_status,
			       MIN(CASE WHEN wanted_character_status = 0 THEN topic_id END) AS topic_id
			FROM wanted_character_base
			GROUP BY character_claim_id
		) wc ON wc.character_claim_id = cc.id
		LEFT JOIN claim_record cr ON cr.id = cc.claim_record_id
		LEFT JOIN character_base cb ON cb.id = cr.character_id
		WHERE cc.is_claimed IS NOT TRUE
		AND cc.id NOT IN (SELECT character_claim_id FROM character_claim_faction)
		AND (wc.id IS NULL OR wc.wanted_character_status = 0)
		AND (cc.show_only_with_active_claim = false OR (cr.id IS NOT NULL AND (cr.claim_expiration_date IS NULL OR cr.claim_expiration_date > NOW())))
		AND (cr.character_id IS NULL OR cb.character_status = 2)
		ORDER BY cc.name
	`)
	if err == nil {
		defer noFactionClaimRows.Close()
		for noFactionClaimRows.Next() {
			var item Entities.CharacterListItem
			if err := noFactionClaimRows.Scan(&item.Id, &item.Name, &item.WantedCharacterId); err == nil {
				item.IsClaim = true
				noFaction.Characters = append(noFaction.Characters, item)
			}
		}
	}

	if len(noFaction.Characters) > 0 {
		factions = append(factions, noFaction)
	}

	c.JSON(http.StatusOK, factions)
}

func GetCharacterAutocomplete(c *gin.Context, db *sql.DB) {
	query := `
		SELECT cb.id, cb.name, cb.avatar FROM character_base cb
		JOIN topics t ON t.id = cb.topic_id AND t.status != ?
		WHERE cb.name LIKE ? AND cb.character_status = 0 ORDER BY cb.name ASC LIMIT 10
	`
	rows, err := db.Query(query, Entities.DeletedTopic, "%"+c.Param("term")+"%")
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get characters: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()
	var characters []Entities.ShortCharacter
	for rows.Next() {
		var tempCharacter Entities.ShortCharacter
		if err := rows.Scan(&tempCharacter.Id, &tempCharacter.Name, &tempCharacter.Avatar); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to scan character: " + err.Error()})
		}
		characters = append(characters, tempCharacter)
	}
	c.JSON(http.StatusOK, characters)
}

func GetMaskAutocomplete(c *gin.Context, db *sql.DB) {
	query := `
		SELECT cpb.id, cpb.mask_name, cpb.user_id, u.username 
		FROM character_profile_base cpb JOIN users u ON cpb.user_id = u.id 
		WHERE cpb.mask_name LIKE ? AND cpb.is_mask = true ORDER BY cpb.mask_name ASC LIMIT 10
	`
	rows, err := db.Query(query, "%"+c.Param("term")+"%")
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get masks: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()
	var masks []Entities.ShortMask
	for rows.Next() {
		var tempMask Entities.ShortMask
		if err := rows.Scan(&tempMask.Id, &tempMask.MaskName, &tempMask.UserId, &tempMask.UserName); err != nil {
			// Log the error and skip this row
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to scan mask: " + err.Error()})
			continue
		}
		masks = append(masks, tempMask)
	}
	c.JSON(http.StatusOK, masks)
}

func GetUserCharacters(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusUnauthorized, Message: "Unauthorized"})
		c.Abort()
		return
	}

	query := "SELECT cb.id, cb.name FROM character_base cb JOIN topics t ON t.id = cb.topic_id AND t.status != ? WHERE cb.user_id = ?"
	rows, err := db.Query(query, Entities.DeletedTopic, userID)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get user characters: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()

	var characters []Entities.ShortCharacter
	for rows.Next() {
		var char Entities.ShortCharacter
		if err := rows.Scan(&char.Id, &char.Name); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to scan character: " + err.Error()})
			c.Abort()
			return
		}
		characters = append(characters, char)
	}

	c.JSON(http.StatusOK, characters)
}

func GetCharacterProfilesByUser(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusUnauthorized, Message: "Unauthorized"})
		c.Abort()
		return
	}

	// Get IDs of profiles for this user
	query := "SELECT cp.id, cp.character_id, cb.name, cp.avatar FROM character_profile_base cp JOIN character_base cb ON cp.character_id = cb.id WHERE cb.user_id = ?"
	rows, err := db.Query(query, userID)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character profiles: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()

	var profiles []Entities.CharacterProfile
	for rows.Next() {
		var id int
		var characterId int
		var name string
		var avatar *string
		if err := rows.Scan(&id, &characterId, &name, &avatar); err != nil {
			continue
		}

		entity, err := Services.GetEntity(int64(id), "character_profile", db)
		if err != nil {
			continue
		}

		if profile, ok := entity.(*Entities.CharacterProfile); ok {
			profile.CharacterId = &characterId
			profile.CharacterName = name
			profile.Avatar = avatar
			profiles = append(profiles, *profile)
		}
	}

	c.JSON(http.StatusOK, profiles)
}

func GetCharacterProfile(c *gin.Context, db *sql.DB) {
	characterID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	// Find profile ID for this character
	var profileID int
	err = db.QueryRow("SELECT id FROM character_profile_base WHERE character_id = ?", characterID).Scan(&profileID)
	if err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character profile not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character profile ID: " + err.Error()})
		}
		c.Abort()
		return
	}

	entity, err := Services.GetEntity(int64(profileID), "character_profile", db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character profile: " + err.Error()})
		c.Abort()
		return
	}

	if profile, ok := entity.(*Entities.CharacterProfile); ok {
		// Fetch character name from character_base and avatar from character_profile_base
		err := db.QueryRow("SELECT cb.name, cpb.avatar FROM character_base cb JOIN character_profile_base cpb ON cb.id = cpb.character_id WHERE cpb.id = ?", profile.Id).Scan(&profile.CharacterName, &profile.Avatar)
		if err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character details: " + err.Error()})
			c.Abort()
			return
		}

		// Check CanEdit
		currentUserID := Services.GetUserIdFromContext(c)
		canEdit := false
		if currentUserID != 0 {
			// Fetch subforum ID for permission check
			var subforumID int
			err = db.QueryRow("SELECT subforum_id FROM topics WHERE id = (SELECT topic_id FROM character_base WHERE id = ?)", profile.CharacterId).Scan(&subforumID)
			if err == nil {
				// Check for "Edit others' topic" permission
				permission := fmt.Sprintf("subforum_edit_others_topic:%d", subforumID)
				if hasPerm, err := Services.HasPermission(currentUserID, permission, db); err == nil && hasPerm {
					canEdit = true
				} else {
					// Check if user is the author of the topic
					var authorUserID int
					err = db.QueryRow("SELECT author_user_id FROM topics WHERE id = (SELECT topic_id FROM character_base WHERE id = ?)", profile.CharacterId).Scan(&authorUserID)
					if err == nil && currentUserID == authorUserID {
						// Check for "Edit own topic" permission
						permission = fmt.Sprintf("subforum_edit_own_topic:%d", subforumID)
						if hasPerm, err := Services.HasPermission(currentUserID, permission, db); err == nil && hasPerm {
							canEdit = true
						}
					}
				}
			}
		}
		profile.CanEdit = &canEdit

		c.JSON(http.StatusOK, profile)
		return
	}

	c.JSON(http.StatusOK, entity)
}

func UploadCharacterProfileAvatar(c *gin.Context, db *sql.DB) {
	characterID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusUnauthorized, Message: "Unauthorized"})
		c.Abort()
		return
	}

	var profileID, ownerID int
	if err := db.QueryRow(
		"SELECT cpb.id, cb.user_id FROM character_profile_base cpb JOIN character_base cb ON cpb.character_id = cb.id WHERE cpb.character_id = ?",
		characterID,
	).Scan(&profileID, &ownerID); err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character profile not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to fetch character profile"})
		}
		c.Abort()
		return
	}
	canEditOthers, _ := Services.HasPermission(userID, "edit_others_character_profiles", db)
	if userID != ownerID && !canEditOthers {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusForbidden, Message: "You do not have permission to edit this character profile"})
		c.Abort()
		return
	}

	saveUploadedProfileAvatar(c, db, profileID)
}

func UploadMaskAvatar(c *gin.Context, db *sql.DB) {
	maskID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid mask ID"})
		c.Abort()
		return
	}

	var ownerID int
	if err := db.QueryRow("SELECT user_id FROM character_profile_base WHERE id = ? AND is_mask = true", maskID).Scan(&ownerID); err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Mask not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to fetch mask"})
		}
		c.Abort()
		return
	}
	if !Services.CanEditMask(Services.GetUserIdFromContext(c), ownerID, db) {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusForbidden, Message: "You do not have permission to update this mask"})
		c.Abort()
		return
	}

	saveUploadedProfileAvatar(c, db, maskID)
}

// saveUploadedProfileAvatar stores the request's "avatar" file on a character profile or mask
// and writes the response.
func saveUploadedProfileAvatar(c *gin.Context, db *sql.DB, profileID int) {
	file, _, err := c.Request.FormFile("avatar")
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "avatar file is required"})
		c.Abort()
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to read uploaded file"})
		c.Abort()
		return
	}

	avatarURL, err := Services.SaveCharacterProfileAvatar(data, profileID, db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: err.Error()})
		c.Abort()
		return
	}

	if _, err := Services.PatchEntity(int64(profileID), "character_profile", map[string]interface{}{"avatar": avatarURL}, db); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to save avatar"})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{"avatar": avatarURL})
}

func CharacterProfileUpdate(c *gin.Context, db *sql.DB) {
	characterID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	// Find profile ID for this character
	var profileID int
	err = db.QueryRow("SELECT id FROM character_profile_base WHERE character_id = ?", characterID).Scan(&profileID)
	if err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character profile not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character profile ID: " + err.Error()})
		}
		c.Abort()
		return
	}

	// The owner or a holder of edit_others_character_profiles (admins); subforum permissions don't apply.
	var ownerID int
	if err := db.QueryRow("SELECT user_id FROM character_base WHERE id = ?", characterID).Scan(&ownerID); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character owner: " + err.Error()})
		c.Abort()
		return
	}
	userID := Services.GetUserIdFromContext(c)
	canEditOthers, _ := Services.HasPermission(userID, "edit_others_character_profiles", db)
	if userID != ownerID && !canEditOthers {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusForbidden, Message: "You do not have permission to edit this character profile"})
		c.Abort()
		return
	}

	var jsonMap map[string]interface{}
	if err := c.ShouldBindJSON(&jsonMap); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	if rejectProfileForbiddenTags(c, db, jsonProfileFieldContents(jsonMap), jsonSignature(jsonMap)) {
		return
	}

	updatedEntity, err := Services.PatchEntity(int64(profileID), "character_profile", jsonMap, db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to update character profile: " + err.Error()})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, updatedEntity)
}

func GetCharacterProfilesByUserAndTopic(c *gin.Context, db *sql.DB) {
	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		c.JSON(http.StatusOK, []Entities.CharacterProfile{})
		return
	}

	topicIDStr := c.Param("topicID")
	topicID, err := strconv.Atoi(topicIDStr)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid topic ID"})
		c.Abort()
		return
	}

	// 1. Get topic type
	var topicType Entities.TopicType
	err = db.QueryRow("SELECT type FROM topics WHERE id = ?", topicID).Scan(&topicType)
	if err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Topic not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get topic type: " + err.Error()})
		}
		c.Abort()
		return
	}

	profiles := []Entities.CharacterProfile{}

	scanCharacterRows := func(rows *sql.Rows) {
		defer rows.Close()
		for rows.Next() {
			var id, characterId int
			var name string
			var avatar *string
			if err := rows.Scan(&id, &characterId, &name, &avatar); err != nil {
				continue
			}
			entity, err := Services.GetEntity(int64(id), "character_profile", db)
			if err != nil {
				continue
			}
			if profile, ok := entity.(*Entities.CharacterProfile); ok {
				profile.CharacterId = &characterId
				profile.CharacterName = name
				profile.Avatar = avatar
				profiles = append(profiles, *profile)
			}
		}
	}

	appendMaskRows := func(rows *sql.Rows) {
		defer rows.Close()
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				continue
			}
			entity, err := Services.GetEntity(int64(id), "character_profile", db)
			if err != nil {
				continue
			}
			if profile, ok := entity.(*Entities.CharacterProfile); ok {
				profiles = append(profiles, *profile)
			}
		}
	}

	switch topicType {
	case Entities.CharacterSheetTopic, Entities.WantedCharacterTopic:
		// Only user profile — return empty character profiles list

	case Entities.GeneralTopic:
		// All user's active characters, no masks
		rows, err := db.Query(`
			SELECT cp.id, cp.character_id, cb.name, cp.avatar
			FROM character_profile_base cp
			JOIN character_base cb ON cp.character_id = cb.id
			WHERE cb.user_id = ? AND cb.character_status = 0 AND cp.is_mask IS NOT TRUE
		`, userID)
		if err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character profiles: " + err.Error()})
			c.Abort()
			return
		}
		scanCharacterRows(rows)

	case Entities.EpisodeTopic:
		var openToEveryone bool
		if err := db.QueryRow("SELECT open_to_everyone FROM episode_base WHERE topic_id = ?", topicID).Scan(&openToEveryone); err != nil {
			Services.LogDBError(db, "querying episode_base", err)
		}

		if openToEveryone {
			// All user's characters + all user's masks
			rows, err := db.Query(`
				SELECT cp.id, cp.character_id, cb.name, cp.avatar
				FROM character_profile_base cp
				JOIN character_base cb ON cp.character_id = cb.id
				WHERE cb.user_id = ? AND cb.character_status = 0 AND cp.is_mask IS NOT TRUE
			`, userID)
			if err != nil {
				_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get episode characters: " + err.Error()})
				c.Abort()
				return
			}
			scanCharacterRows(rows)

			maskRows, err := db.Query(`
				SELECT id FROM character_profile_base WHERE user_id = ? AND is_mask = true
			`, userID)
			if err == nil {
				appendMaskRows(maskRows)
			}
		} else {
			// Only characters and masks associated with this episode
			rows, err := db.Query(`
				SELECT cp.id, cp.character_id, cb.name, cp.avatar
				FROM character_profile_base cp
				JOIN character_base cb ON cp.character_id = cb.id
				JOIN episode_character ec ON cb.id = ec.character_id
				JOIN episode_base e ON ec.episode_id = e.id
				WHERE cb.user_id = ? AND e.topic_id = ? AND cp.is_mask IS NOT TRUE
			`, userID, topicID)
			if err != nil {
				_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get episode characters: " + err.Error()})
				c.Abort()
				return
			}
			scanCharacterRows(rows)

			maskRows, err := db.Query(`
				SELECT cpb.id
				FROM character_profile_base cpb
				JOIN episode_mask em ON cpb.id = em.mask_id
				JOIN episode_base e ON em.episode_id = e.id
				WHERE cpb.user_id = ? AND e.topic_id = ? AND cpb.is_mask = true
			`, userID, topicID)
			if err == nil {
				appendMaskRows(maskRows)
			}
		}
	}

	c.JSON(http.StatusOK, profiles)
}

func AcceptCharacter(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	// 1. Change character's status to Active (0)
	var userID int
	var name string
	var avatar *string
	var topicID int
	var subforumID int
	var acceptOldCharStatus int
	err = tx.QueryRow(`SELECT cb.user_id, cb.name, cb.avatar, cb.topic_id, COALESCE(t.subforum_id, 0), cb.character_status
		FROM character_base cb JOIN topics t ON cb.topic_id = t.id WHERE cb.id = ?`, id).Scan(&userID, &name, &avatar, &topicID, &subforumID, &acceptOldCharStatus)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		c.Abort()
		return
	}

	_, err = tx.Exec("UPDATE character_base SET character_status = 0 WHERE id = ?", id)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to update character status"})
		c.Abort()
		return
	}

	// 2. Ensure an active character profile exists — create one only if none exists yet
	var profileID int64
	err = tx.QueryRow("SELECT id FROM character_profile_base WHERE character_id = ? AND is_mask IS NOT TRUE LIMIT 1", id).Scan(&profileID)
	if err == sql.ErrNoRows {
		profile := Entities.CharacterProfile{
			CharacterId:   &id,
			CharacterName: name,
			Avatar:        avatar,
		}
		_, profileID, err = Services.CreateEntity("character_profile", &profile, tx)
		if err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to create character profile: " + err.Error()})
			c.Abort()
			return
		}
	} else if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to check character profile: " + err.Error()})
		c.Abort()
		return
	} else {
		// Profile already exists — unarchive it
		if _, err = tx.Exec("UPDATE character_profile_base SET is_archived = false WHERE character_id = ? AND is_mask IS NOT TRUE", id); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to unarchive character profile: " + err.Error()})
			c.Abort()
			return
		}
	}

	var claimRecordId int
	var claimId int
	if err := tx.QueryRow("SELECT id, claim_id FROM claim_record WHERE character_id = ? ORDER BY claim_date DESC LIMIT 1", id).Scan(&claimRecordId, &claimId); err == nil {
		if _, err := tx.Exec("UPDATE claim_record SET claim_expiration_date = NOW() WHERE id = ?", claimRecordId); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to close claim record: " + err.Error()})
			c.Abort()
			return
		}
		if _, err := tx.Exec("UPDATE character_claim SET is_claimed = true, claim_record_id = ? WHERE id = ?", claimRecordId, claimId); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to update character claim: " + err.Error()})
			c.Abort()
			return
		}
	}

	Services.AddTopicActivityLog(tx, 0, int64(topicID), "character_status_changed", acceptOldCharStatus, int(Entities.ActiveCharacter))

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	// 3. Send event to EventBus
	Events.Publish(db, Events.CharacterStatusChanged, Events.CharacterStatusChangedEvent{
		CharacterID: id,
		UserID:      userID,
		OldStatus:   Entities.CharacterStatus(acceptOldCharStatus),
		NewStatus:   Entities.ActiveCharacter,
	})
	Events.Publish(db, Events.CharacterAccepted, Events.CharacterAcceptedEvent{
		CharacterID:   id,
		CharacterName: name,
		UserID:        userID,
		TopicID:       topicID,
		SubforumID:    subforumID,
	})

	c.JSON(http.StatusOK, gin.H{"message": "Character accepted", "profile_id": profileID})
}

func GetMask(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid mask ID"})
		c.Abort()
		return
	}

	entity, err := Services.GetEntity(int64(id), "character_profile", db)
	if err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Mask not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get mask: " + err.Error()})
		}
		c.Abort()
		return
	}

	if profile, ok := entity.(*Entities.CharacterProfile); ok {
		// Masks must have is_mask = true and character_id = null
		var isMask bool
		var avatar *string
		var userID int
		err := db.QueryRow("SELECT is_mask, mask_name, avatar, user_id FROM character_profile_base WHERE id = ?", profile.Id).Scan(&isMask, &profile.MaskName, &avatar, &userID)
		if err != nil || !isMask {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Mask not found"})
			c.Abort()
			return
		}

		if profile.MaskName != nil {
			profile.CharacterName = *profile.MaskName
		}
		profile.Avatar = avatar

		canEdit := Services.CanEditMask(Services.GetUserIdFromContext(c), userID, db)
		profile.CanEdit = &canEdit

		c.JSON(http.StatusOK, profile)
		return
	}

	c.JSON(http.StatusBadRequest, gin.H{"error": "Entity is not a valid character profile"})
}

func CreateMask(c *gin.Context, db *sql.DB) {
	var req struct {
		MaskName     string                               `json:"mask_name" binding:"required"`
		Avatar       *string                              `json:"avatar"`
		CustomFields map[string]Entities.CustomFieldValue `json:"custom_fields"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	userID := Services.GetUserIdFromContext(c)
	if userID == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusUnauthorized, Message: "Unauthorized"})
		c.Abort()
		return
	}

	values := make(map[string]interface{}, len(req.CustomFields))
	for name, field := range req.CustomFields {
		values[name] = field.Content
	}
	if rejectProfileForbiddenTags(c, db, values, "") {
		return
	}

	isMaskTrue := true
	mask := Entities.CharacterProfile{
		UserId:   &userID,
		MaskName: &req.MaskName,
		Avatar:   req.Avatar,
		IsMask:   &isMaskTrue, // Constraint: Masks always have is_mask = true
	}
	mask.CustomFields.CustomFields = req.CustomFields

	createdEntity, maskID, err := Services.CreateEntity("character_profile", &mask, db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to create mask: " + err.Error()})
		c.Abort()
		return
	}

	c.JSON(http.StatusCreated, gin.H{"id": maskID, "entity": createdEntity})
}

func UpdateMask(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid mask ID"})
		c.Abort()
		return
	}

	// 1. Only the owner or a holder of edit_others_masks can update the mask
	var ownerID int
	err = db.QueryRow("SELECT user_id FROM character_profile_base WHERE id = ? AND is_mask = true", id).Scan(&ownerID)
	if err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Mask not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to verify ownership: " + err.Error()})
		}
		c.Abort()
		return
	}

	if !Services.CanEditMask(Services.GetUserIdFromContext(c), ownerID, db) {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusForbidden, Message: "You do not have permission to update this mask"})
		c.Abort()
		return
	}

	// 2. Use a generic map for binding, matching the working CharacterProfileUpdate logic
	var jsonMap map[string]interface{}
	if err := c.ShouldBindJSON(&jsonMap); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	if rejectProfileForbiddenTags(c, db, jsonProfileFieldContents(jsonMap), jsonSignature(jsonMap)) {
		return
	}

	updatedEntity, err := Services.PatchEntity(int64(id), "character_profile", jsonMap, db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to update mask: " + err.Error()})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, updatedEntity)
}

func GetUserMasks(c *gin.Context, db *sql.DB) {
	userIDStr := c.Param("userID")
	userID, err := strconv.Atoi(userIDStr)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid user ID"})
		c.Abort()
		return
	}

	query := "SELECT id, mask_name, avatar FROM character_profile_base WHERE user_id = ? AND is_mask = true"
	rows, err := db.Query(query, userID)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get user masks: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()

	// All masks in the list share an owner, so one check covers them.
	canEdit := Services.CanEditMask(Services.GetUserIdFromContext(c), userID, db)

	var masks []Entities.CharacterProfile = []Entities.CharacterProfile{}
	for rows.Next() {
		var id int
		var maskName *string
		var avatar *string
		if err := rows.Scan(&id, &maskName, &avatar); err != nil {
			continue
		}

		// Fetch the full entity to get custom fields
		entity, err := Services.GetEntity(int64(id), "character_profile", db)
		if err != nil {
			continue
		}

		if profile, ok := entity.(*Entities.CharacterProfile); ok {
			profile.MaskName = maskName
			if maskName != nil {
				profile.CharacterName = *maskName
			}
			profile.Avatar = avatar

			profile.CanEdit = &canEdit

			masks = append(masks, *profile)
		}
	}

	c.JSON(http.StatusOK, masks)
}

func GetCharacterClaims(c *gin.Context, db *sql.DB) {
	factions, err := Services.GetFullFactionTree(db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get faction tree: " + err.Error()})
		c.Abort()
		return
	}

	response := make([]Entities.ClaimFactionResponse, len(factions))
	factionMap := make(map[int]*Entities.ClaimFactionResponse)
	for i, f := range factions {
		response[i] = Entities.ClaimFactionResponse{
			Id:            f.Id,
			Name:          f.Name,
			ParentId:      f.ParentId,
			Level:         f.Level,
			Description:   f.Description,
			Icon:          f.Icon,
			ShowOnProfile: f.ShowOnProfile,
			FactionStatus: f.FactionStatus,
			Claims:        []Entities.CharacterClaim{},
		}
		factionMap[f.Id] = &response[i]
	}

	claimQuery := `
		WITH RankedFactions AS (
			SELECT
				cc.id,
				cc.name,
				cc.description,
				cc.is_claimed,
				cc.claim_record_id,
				cc.can_change_name,
				cc.show_only_with_active_claim,
				f.id AS faction_id,
				ROW_NUMBER() OVER(PARTITION BY cc.id ORDER BY f.level DESC) AS rn
			FROM character_claim cc
			JOIN character_claim_faction ccf ON cc.id = ccf.character_claim_id
			JOIN factions f ON ccf.faction_id = f.id
		)
		SELECT id, name, description, is_claimed, claim_record_id, can_change_name, show_only_with_active_claim, faction_id
		FROM RankedFactions
		WHERE rn = 1
	`
	claimRows, err := db.Query(claimQuery)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character claims: " + err.Error()})
		c.Abort()
		return
	}
	defer claimRows.Close()

	for claimRows.Next() {
		var claim Entities.CharacterClaim
		var factionID int
		if err := claimRows.Scan(&claim.Id, &claim.Name, &claim.Description, &claim.IsClaimed, &claim.ClaimRecordId, &claim.CanChangeName, &claim.ShowOnlyWithActiveClaim, &factionID); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to scan character claim: " + err.Error()})
			c.Abort()
			return
		}
		if faction, ok := factionMap[factionID]; ok {
			faction.Claims = append(faction.Claims, claim)
		}
	}

	c.JSON(http.StatusOK, response)
}

type CreateCharacterClaimRequest struct {
	Claim      Entities.CharacterClaim `json:"claim" binding:"required"`
	FactionIDs []int                   `json:"faction_ids" binding:"required"`
}

func CreateCharacterClaim(c *gin.Context, db *sql.DB) {
	var req CreateCharacterClaimRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		"INSERT INTO character_claim (name, description, is_claimed, can_change_name, show_only_with_active_claim) VALUES (?, ?, ?, ?, ?)",
		req.Claim.Name, req.Claim.Description, req.Claim.IsClaimed, req.Claim.CanChangeName, req.Claim.ShowOnlyWithActiveClaim,
	)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to insert character claim: " + err.Error()})
		c.Abort()
		return
	}

	claimID, err := res.LastInsertId()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get claim ID"})
		c.Abort()
		return
	}

	for _, factionID := range req.FactionIDs {
		if _, err := tx.Exec("INSERT INTO character_claim_faction (character_claim_id, faction_id) VALUES (?, ?)", claimID, factionID); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: fmt.Sprintf("Failed to insert faction %d: %s", factionID, err.Error())})
			c.Abort()
			return
		}
	}

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	req.Claim.Id = int(claimID)
	c.JSON(http.StatusOK, req.Claim)
}

func DeleteCharacterClaim(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid claim ID"})
		c.Abort()
		return
	}

	// Reject if any claim record is still active (not yet expired)
	var activeCount int
	if err := db.QueryRow(
		"SELECT COUNT(*) FROM claim_record WHERE claim_id = ? AND (claim_expiration_date IS NULL OR claim_expiration_date >= NOW())",
		id,
	).Scan(&activeCount); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to check active claim records: " + err.Error()})
		c.Abort()
		return
	}
	if activeCount > 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusConflict, Message: "Cannot delete claim: there are active claim records"})
		c.Abort()
		return
	}

	// Reject if a character was ever created from this claim
	var characterCount int
	if err := db.QueryRow(
		"SELECT COUNT(*) FROM claim_record WHERE claim_id = ? AND character_id IS NOT NULL",
		id,
	).Scan(&characterCount); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to check linked characters: " + err.Error()})
		c.Abort()
		return
	}
	if characterCount > 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusConflict, Message: "Cannot delete claim: a character has been created from this claim"})
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM character_claim_faction WHERE character_claim_id = ?", id); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to delete claim factions: " + err.Error()})
		c.Abort()
		return
	}

	result, err := tx.Exec("DELETE FROM character_claim WHERE id = ?", id)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to delete claim: " + err.Error()})
		c.Abort()
		return
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Claim not found"})
		c.Abort()
		return
	}

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Claim deleted"})
}

// CloseActiveClaimRecord expires the active claim record for a given claim and cleans up references on character_claim and wanted_character_base.
func CloseActiveClaimRecord(c *gin.Context, db *sql.DB) {
	recordID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid claim record ID"})
		c.Abort()
		return
	}

	var claimID int
	if err := db.QueryRow("SELECT claim_id FROM claim_record WHERE id = ?", recordID).Scan(&claimID); err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Claim record not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to fetch claim record: " + err.Error()})
		}
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	if _, err := tx.Exec("UPDATE claim_record SET claim_expiration_date = NOW() WHERE id = ?", recordID); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to expire claim record: " + err.Error()})
		c.Abort()
		return
	}

	if _, err := tx.Exec("UPDATE character_claim SET claim_record_id = NULL WHERE claim_record_id = ?", recordID); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to unlink claim record from claim: " + err.Error()})
		c.Abort()
		return
	}

	if _, err := tx.Exec("UPDATE wanted_character_base SET is_claimed = false WHERE character_claim_id = ?", claimID); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to reset wanted character claim status: " + err.Error()})
		c.Abort()
		return
	}

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Claim record closed"})
}

func DeactivateCharacter(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	res, found, err := Services.DeactivateCharacterInTx(tx, db, id)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: err.Error()})
		c.Abort()
		return
	}
	if !found {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		c.Abort()
		return
	}

	Services.AddTopicActivityLog(tx, 0, res.TopicID, "character_status_changed", res.OldCharStatus, int(Entities.InactiveCharacter))
	Services.AddTopicActivityLog(tx, 0, res.TopicID, "topic_status_changed", res.OldTopicStatus, int(Entities.InactiveTopic))

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	Services.PublishCharacterDeactivatedEvents(db, res)

	var topicStatus Entities.TopicStatus
	if err := db.QueryRow("SELECT status FROM topics WHERE id = ?", res.TopicID).Scan(&topicStatus); err != nil {
		Services.LogDBError(db, "querying topics", err)
	}

	c.JSON(http.StatusOK, gin.H{
		"character_status": Entities.InactiveCharacter,
		"topic_status":     topicStatus,
	})
}

func DeclineCharacter(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	var charDeclineTopicID int64
	var charDeclineOldTopicStatus int
	var charDeclineOldCharStatus int
	var charDeclineUserID int
	if err := db.QueryRow("SELECT t.id, t.status, cb.character_status, cb.user_id FROM topics t JOIN character_base cb ON cb.topic_id = t.id WHERE cb.id = ?", id).Scan(&charDeclineTopicID, &charDeclineOldTopicStatus, &charDeclineOldCharStatus, &charDeclineUserID); err != nil {
		Services.LogDBError(db, "querying topics", err)
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	result, err := tx.Exec("UPDATE character_base SET character_status = ? WHERE id = ?", Entities.DeclinedCharacter, id)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to decline character: " + err.Error()})
		c.Abort()
		return
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		c.Abort()
		return
	}

	_, err = tx.Exec("UPDATE topics SET status = ? WHERE id = (SELECT topic_id FROM character_base WHERE id = ?)", Entities.InactiveTopic, id)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to deactivate character topic: " + err.Error()})
		c.Abort()
		return
	}

	Services.AddTopicActivityLog(tx, 0, charDeclineTopicID, "character_status_changed", charDeclineOldCharStatus, int(Entities.DeclinedCharacter))
	Services.AddTopicActivityLog(tx, 0, charDeclineTopicID, "topic_status_changed", charDeclineOldTopicStatus, int(Entities.InactiveTopic))

	// Expire the claim record and free up the claim slot
	var claimRecordId int
	var claimId int
	if err := tx.QueryRow("SELECT id, claim_id FROM claim_record WHERE character_id = ? ORDER BY claim_date DESC LIMIT 1", id).Scan(&claimRecordId, &claimId); err == nil {
		if _, err := tx.Exec("UPDATE claim_record SET claim_expiration_date = DATE_SUB(NOW(), INTERVAL 1 MINUTE) WHERE id = ?", claimRecordId); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to expire claim record: " + err.Error()})
			c.Abort()
			return
		}
		if _, err := tx.Exec("UPDATE character_claim SET claim_record_id = NULL WHERE id = ?", claimId); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to reset character claim: " + err.Error()})
			c.Abort()
			return
		}
		if _, err := tx.Exec("UPDATE wanted_character_base SET is_claimed = false WHERE character_claim_id = ?", claimId); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to free wanted character: " + err.Error()})
			c.Abort()
			return
		}
	}

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	Events.Publish(db, Events.CharacterStatusChanged, Events.CharacterStatusChangedEvent{
		CharacterID: id,
		UserID:      charDeclineUserID,
		OldStatus:   Entities.CharacterStatus(charDeclineOldCharStatus),
		NewStatus:   Entities.DeclinedCharacter,
	})

	c.JSON(http.StatusOK, gin.H{"character_status": Entities.DeclinedCharacter})
}

func PendingCharacter(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	var currentStatus Entities.CharacterStatus
	var pendingUserID int
	if err := db.QueryRow("SELECT character_status, user_id FROM character_base WHERE id = ?", id).Scan(&currentStatus, &pendingUserID); err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to fetch character: " + err.Error()})
		}
		c.Abort()
		return
	}

	if currentStatus != Entities.InactiveCharacter && currentStatus != Entities.DeclinedCharacter {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusForbidden, Message: "Only inactive or declined characters can be moved to pending"})
		c.Abort()
		return
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	result, err := tx.Exec("UPDATE character_base SET character_status = ? WHERE id = ?", Entities.PendingCharacter, id)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to set character to pending: " + err.Error()})
		c.Abort()
		return
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		c.Abort()
		return
	}

	var prevClaimId int
	var prevUserId int
	if err := tx.QueryRow("SELECT claim_id, user_id FROM claim_record WHERE character_id = ? ORDER BY claim_date DESC LIMIT 1", id).Scan(&prevClaimId, &prevUserId); err == nil {
		if err := attachPendingClaimRecord(tx, prevClaimId, prevUserId, int64(id)); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: err.Error()})
			c.Abort()
			return
		}
	}

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	Events.Publish(db, Events.CharacterStatusChanged, Events.CharacterStatusChangedEvent{
		CharacterID: id,
		UserID:      pendingUserID,
		OldStatus:   currentStatus,
		NewStatus:   Entities.PendingCharacter,
	})

	c.JSON(http.StatusOK, gin.H{"character_status": Entities.PendingCharacter})
}

func ActivateCharacter(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid character ID"})
		c.Abort()
		return
	}

	var charActivateTopicID int64
	var charActivateOldTopicStatus int
	var charActivateOldCharStatus int
	var charActivateUserID int
	if err := db.QueryRow("SELECT t.id, t.status, cb.character_status, cb.user_id FROM topics t JOIN character_base cb ON cb.topic_id = t.id WHERE cb.id = ?", id).Scan(&charActivateTopicID, &charActivateOldTopicStatus, &charActivateOldCharStatus, &charActivateUserID); err != nil {
		Services.LogDBError(db, "querying topics", err)
	}

	tx, err := db.Begin()
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to start transaction"})
		c.Abort()
		return
	}
	defer tx.Rollback()

	result, err := tx.Exec("UPDATE character_base SET character_status = ? WHERE id = ?", Entities.ActiveCharacter, id)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to activate character: " + err.Error()})
		c.Abort()
		return
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		c.Abort()
		return
	}

	// Only restore the topic to active if it is currently inactive — never override FullTopic
	_, err = tx.Exec(
		"UPDATE topics SET status = ? WHERE id = (SELECT topic_id FROM character_base WHERE id = ?) AND status = ?",
		Entities.ActiveTopic, id, Entities.InactiveTopic,
	)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to activate character topic: " + err.Error()})
		c.Abort()
		return
	}

	Services.AddTopicActivityLog(tx, 0, charActivateTopicID, "character_status_changed", charActivateOldCharStatus, int(Entities.ActiveCharacter))
	if charActivateOldTopicStatus == int(Entities.InactiveTopic) {
		Services.AddTopicActivityLog(tx, 0, charActivateTopicID, "topic_status_changed", charActivateOldTopicStatus, int(Entities.ActiveTopic))
	}

	_, err = tx.Exec("UPDATE character_profile_base SET is_archived = false WHERE character_id = ?", id)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to unarchive character profiles: " + err.Error()})
		c.Abort()
		return
	}

	if err := tx.Commit(); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to commit transaction"})
		c.Abort()
		return
	}

	Events.Publish(db, Events.CharacterStatusChanged, Events.CharacterStatusChangedEvent{
		CharacterID: id,
		UserID:      charActivateUserID,
		OldStatus:   Entities.CharacterStatus(charActivateOldCharStatus),
		NewStatus:   Entities.ActiveCharacter,
	})
	Events.Publish(db, Events.CharacterActivated, Events.CharacterActivatedEvent{CharacterID: id})

	var topicStatus Entities.TopicStatus
	if err := db.QueryRow("SELECT status FROM topics WHERE id = (SELECT topic_id FROM character_base WHERE id = ?)", id).Scan(&topicStatus); err != nil {
		Services.LogDBError(db, "querying topics", err)
	}

	c.JSON(http.StatusOK, gin.H{
		"character_status": Entities.ActiveCharacter,
		"topic_status":     topicStatus,
	})
}

func CharacterFieldSchema(c *gin.Context, db *sql.DB) {
	rows, err := db.Query("SELECT DISTINCT field_machine_name, field_type FROM character_main WHERE field_machine_name IS NOT NULL ORDER BY field_machine_name ASC")
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to query field schema: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()

	result := []Entities.FieldSchema{}
	for rows.Next() {
		var f Entities.FieldSchema
		if err := rows.Scan(&f.MachineName, &f.FieldType); err != nil {
			continue
		}
		result = append(result, f)
	}

	c.JSON(http.StatusOK, gin.H{"fields": result})
}

func coerceFilterValue(val string) interface{} {
	switch val {
	case "true":
		return true
	case "false":
		return false
	default:
		return val
	}
}

func buildCustomFieldFilters(c *gin.Context, flatAlias, baseAlias string, allowedBaseFields map[string]string, fieldConfigs []Entities.CustomFieldConfig) (string, []interface{}) {
	var wheres []string
	var args []interface{}
	customFieldNames := map[string]bool{}
	for _, fc := range fieldConfigs {
		customFieldNames[fc.MachineFieldName] = true
	}
	addFilter := func(col, val string) {
		if val == "false" {
			wheres = append(wheres, "("+col+" = false OR "+col+" IS NULL)")
		} else {
			wheres = append(wheres, col+" = ?")
			args = append(args, coerceFilterValue(val))
		}
	}
	for key, values := range c.Request.URL.Query() {
		val := values[0]
		if col, ok := allowedBaseFields[key]; ok {
			addFilter(col, val)
		} else if customFieldNames[key] {
			addFilter(fmt.Sprintf("%s.`%s`", flatAlias, key), val)
		}
	}
	clause := ""
	if len(wheres) > 0 {
		clause = " AND " + strings.Join(wheres, " AND ")
	}
	return clause, args
}

func CustomFieldList(c *gin.Context, db *sql.DB) {
	machineName := c.Param("machine_name")

	var configJSON string
	err := db.QueryRow("SELECT config FROM custom_field_config WHERE entity_type = 'character'").Scan(&configJSON)
	if err != nil {
		if err == sql.ErrNoRows {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "No character field config found"})
		} else {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to load field config: " + err.Error()})
		}
		c.Abort()
		return
	}

	var fieldConfigs []Entities.CustomFieldConfig
	if err := json.Unmarshal([]byte(configJSON), &fieldConfigs); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to parse field config: " + err.Error()})
		c.Abort()
		return
	}

	var matched *Entities.CustomFieldConfig
	for i := range fieldConfigs {
		if fieldConfigs[i].MachineFieldName == machineName {
			matched = &fieldConfigs[i]
			break
		}
	}
	if matched == nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Custom field not found"})
		c.Abort()
		return
	}
	if matched.FieldType != "string" {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Field is not of type string"})
		c.Abort()
		return
	}

	baseFields := map[string]string{
		"character_status": "cb.character_status",
		"is_archived":      "cb.is_archived",
		"user_id":          "cb.user_id",
		"topic_status":     "t.status",
	}
	filterClause, filterArgs := buildCustomFieldFilters(c, "cf", "cb", baseFields, fieldConfigs)

	query := fmt.Sprintf(
		"SELECT cf.`%s`, cb.id, cb.name FROM character_flattened cf JOIN character_base cb ON cb.id = cf.entity_id LEFT JOIN topics t ON t.id = cb.topic_id WHERE cf.`%s` IS NOT NULL AND cf.`%s` != '' AND (t.status IS NULL OR t.status != ?)%s ORDER BY cf.`%s` ASC",
		machineName, machineName, machineName, filterClause, machineName,
	)
	rows, err := db.Query(query, append([]interface{}{Entities.DeletedTopic}, filterArgs...)...)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to query field values: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()

	type FieldValue struct {
		Value      string                     `json:"value"`
		Characters []*Entities.ShortCharacter `json:"characters"`
	}

	values := []FieldValue{}
	indexByValue := map[string]int{}
	for rows.Next() {
		var val string
		var charID int
		var charName string
		if err := rows.Scan(&val, &charID, &charName); err != nil {
			continue
		}
		if idx, exists := indexByValue[val]; exists {
			values[idx].Characters = append(values[idx].Characters, &Entities.ShortCharacter{Id: charID, Name: charName})
		} else {
			indexByValue[val] = len(values)
			values = append(values, FieldValue{Value: val, Characters: []*Entities.ShortCharacter{{Id: charID, Name: charName}}})
		}
	}

	c.JSON(http.StatusOK, gin.H{"human_field_name": matched.HumanFieldName, "values": values})
}

type AdminCharacterListItem struct {
	Id                    int                      `json:"id"`
	Name                  string                   `json:"name"`
	CharacterStatus       Entities.CharacterStatus `json:"character_status"`
	UserId                int                      `json:"user_id"`
	Username              string                   `json:"username"`
	DateLastPost          *time.Time               `json:"date_last_post"`
	DateCreated           time.Time                `json:"date_created"`
	DateLastPostLocalized *string                  `json:"date_last_post_localized,omitempty"`
	DateCreatedLocalized  string                   `json:"date_created_localized,omitempty"`
}

func GetAdminCharacterList(c *gin.Context, db *sql.DB) {
	const perPage = 20

	page := 1
	if p, err := strconv.Atoi(c.Query("page")); err == nil && p > 0 {
		page = p
	}
	offset := (page - 1) * perPage

	where := " WHERE 1=1"
	var args []interface{}

	if userIDStr := c.Query("user_id"); userIDStr != "" {
		if userID, err := strconv.Atoi(userIDStr); err == nil {
			where += " AND cb.user_id = ?"
			args = append(args, userID)
		}
	}

	if statusStr := c.Query("character_status"); statusStr != "" {
		if status, err := strconv.Atoi(statusStr); err == nil {
			where += " AND cb.character_status = ?"
			args = append(args, status)
		}
	}

	var total int
	countArgs := make([]interface{}, len(args))
	copy(countArgs, args)
	if err := db.QueryRow(`SELECT COUNT(*) FROM character_base cb JOIN users u ON u.id = cb.user_id`+where, countArgs...).Scan(&total); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to count characters: " + err.Error()})
		c.Abort()
		return
	}

	query := `
		SELECT
			cb.id,
			cb.name,
			cb.character_status,
			u.id,
			u.username,
			cb.date_last_post,
			t.date_created
		FROM character_base cb
		JOIN users u ON u.id = cb.user_id
		JOIN topics t ON t.id = cb.topic_id
	` + where + " ORDER BY cb.name ASC LIMIT ? OFFSET ?"
	args = append(args, perPage, offset)

	rows, err := db.Query(query, args...)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get character list: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()

	characters := []AdminCharacterListItem{}
	for rows.Next() {
		var ch AdminCharacterListItem
		if err := rows.Scan(&ch.Id, &ch.Name, &ch.CharacterStatus, &ch.UserId, &ch.Username, &ch.DateLastPost, &ch.DateCreated); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to scan character: " + err.Error()})
			c.Abort()
			return
		}
		if ch.DateLastPost != nil {
			s := Services.LocalizeTime(c, *ch.DateLastPost)
			ch.DateLastPostLocalized = &s
		}
		ch.DateCreatedLocalized = Services.LocalizeTime(c, ch.DateCreated)
		characters = append(characters, ch)
	}

	c.JSON(http.StatusOK, gin.H{
		"data":     characters,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

type ArchivingWarningItem struct {
	Id                    int        `json:"id"`
	Name                  string     `json:"name"`
	UserId                int        `json:"user_id"`
	Username              string     `json:"username"`
	DateLastPost          *time.Time `json:"date_last_post"`
	DateLastPostLocalized *string    `json:"date_last_post_localized,omitempty"`
	DaysLeft              int        `json:"days_left"`
	ArchivalDate          string     `json:"archival_date"`
}

func GetArchivingWarnings(c *gin.Context, db *sql.DB) {
	autoArchivingDays := Services.GetAutoArchivingDays(db)
	warningThreshold := autoArchivingDays - 10

	rows, err := db.Query(`
		(
			SELECT
				cb.id,
				cb.name,
				cb.user_id,
				u.username,
				cb.date_last_post,
				? + ats.extra_days - DATEDIFF(NOW(), ats.start_date) AS days_left,
				DATE_FORMAT(DATE_ADD(ats.start_date, INTERVAL ? + ats.extra_days DAY), '%Y-%m-%d') AS archival_date
			FROM character_base cb
			JOIN users u ON u.id = cb.user_id
			JOIN absence_timer_start ats ON ats.character_id = cb.id
			LEFT JOIN absent_users au ON au.user_id = cb.user_id
				AND au.absence_start_date <= NOW() AND au.absence_end_date >= NOW() AND au.is_deleted = 0
			LEFT JOIN auto_archiving_immunity aai ON aai.character_id = cb.id
				AND aai.end_date >= NOW()
				AND aai.start_date <= DATE_ADD(ats.start_date, INTERVAL ? + ats.extra_days DAY)
			WHERE cb.character_status = ?
			AND u.user_status = ?
			AND DATEDIFF(NOW(), ats.start_date) - ats.extra_days >= ?
			AND au.id IS NULL
			AND aai.id IS NULL
		)
		UNION
		(
			SELECT
				cb.id,
				cb.name,
				cb.user_id,
				u.username,
				cb.date_last_post,
				DATEDIFF(aai_exp.end_date, NOW()) AS days_left,
				DATE_FORMAT(aai_exp.end_date, '%Y-%m-%d') AS archival_date
			FROM character_base cb
			JOIN users u ON u.id = cb.user_id
			JOIN absence_timer_start ats ON ats.character_id = cb.id
			JOIN (
				SELECT character_id, MAX(end_date) AS end_date
				FROM auto_archiving_immunity
				WHERE end_date >= NOW()
				GROUP BY character_id
			) aai_exp ON aai_exp.character_id = cb.id
			LEFT JOIN absent_users au ON au.user_id = cb.user_id
				AND au.absence_start_date <= NOW() AND au.absence_end_date >= NOW() AND au.is_deleted = 0
			WHERE cb.character_status = ?
			AND u.user_status = ?
			AND DATEDIFF(aai_exp.end_date, NOW()) <= 10
			AND ? - (DATEDIFF(aai_exp.end_date, ats.start_date) - ats.extra_days) <= 0
			AND au.id IS NULL
		)
		ORDER BY days_left ASC
	`, autoArchivingDays, autoArchivingDays, autoArchivingDays, Entities.ActiveCharacter, Entities.ActiveUser, warningThreshold,
		Entities.ActiveCharacter, Entities.ActiveUser, autoArchivingDays)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to get archiving warnings: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()

	characters := []ArchivingWarningItem{}
	for rows.Next() {
		var ch ArchivingWarningItem
		if err := rows.Scan(&ch.Id, &ch.Name, &ch.UserId, &ch.Username, &ch.DateLastPost, &ch.DaysLeft, &ch.ArchivalDate); err != nil {
			_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to scan character: " + err.Error()})
			c.Abort()
			return
		}
		if ch.DateLastPost != nil {
			s := Services.LocalizeTime(c, *ch.DateLastPost)
			ch.DateLastPostLocalized = &s
		}
		characters = append(characters, ch)
	}

	c.JSON(http.StatusOK, characters)
}

func CharacterProfileFieldSchema(c *gin.Context, db *sql.DB) {
	rows, err := db.Query("SELECT DISTINCT field_machine_name, field_type FROM character_profile_main WHERE field_machine_name IS NOT NULL ORDER BY field_machine_name ASC")
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to query field schema: " + err.Error()})
		c.Abort()
		return
	}
	defer rows.Close()

	result := []Entities.FieldSchema{}
	for rows.Next() {
		var f Entities.FieldSchema
		if err := rows.Scan(&f.MachineName, &f.FieldType); err != nil {
			continue
		}
		result = append(result, f)
	}

	c.JSON(http.StatusOK, gin.H{"fields": result})
}
