package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func GetPostById(id int, db *sql.DB, currencyActive bool) (*Entities.Post, error) {
	return GetPostByIdForUser(id, 0, db, currencyActive)
}

func GetPostByIdForUser(id int, userID int, db *sql.DB, currencyActive bool) (*Entities.Post, error) {
	// 1. Get custom field columns from the config table
	var configJSON string
	err := db.QueryRow("SELECT config FROM custom_field_config WHERE entity_type = 'character_profile'").Scan(&configJSON)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to get character profile config: %w", err)
	}

	var customConfig []Entities.CustomFieldConfig
	if configJSON != "" {
		if err := json.Unmarshal([]byte(configJSON), &customConfig); err != nil {
			return nil, fmt.Errorf("failed to parse character profile config: %w", err)
		}
	}

	var flattenedCols []string
	for _, field := range customConfig {
		flattenedCols = append(flattenedCols, "cpf."+field.MachineFieldName)
	}

	colsSelect := ""
	if len(flattenedCols) > 0 {
		colsSelect = ", " + strings.Join(flattenedCols, ", ")
	}

	currencyJoin := ""
	if currencyActive {
		colsSelect += ", COALESCE(cua.amount, 0) as currency_amount"
		currencyJoin = "LEFT JOIN currency_user_account cua ON p.author_user_id = cua.user_id"
	}

	// 2. Construct the main query
	query := fmt.Sprintf(`
		SELECT
			p.id, p.topic_id, p.author_user_id, p.date_created, p.content, p.use_character_profile,
			p.is_gm_post,
			u.username, u.avatar, u.total_posts, u.total_general_posts,
			cp.id as character_profile_id, cp.character_id, cb.name as character_name, cp.avatar as character_avatar, cp.mask_name, cp.is_mask, cp.signature as character_signature,
			u.signature as user_signature
			%s
		FROM posts p
		LEFT JOIN users u ON p.author_user_id = u.id
		LEFT JOIN character_profile_base cp ON p.character_profile_id = cp.id
		LEFT JOIN character_base cb ON cp.character_id = cb.id
		LEFT JOIN character_profile_flattened cpf ON cp.id = cpf.entity_id
		%s
		WHERE p.id = ?
	`, colsSelect, currencyJoin)

	// 3. Scan and process results
	rows, err := db.Query(query, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get post: %w", err)
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, sql.ErrNoRows
	}

	cols, _ := rows.Columns()

	// Find date_created column index to scan it directly into time.Time
	dateCreatedIdx := -1
	for i, col := range cols {
		if col == "date_created" {
			dateCreatedIdx = i
			break
		}
	}

	values := make([]interface{}, len(cols))
	var dateCreated time.Time
	for i := range values {
		if i == dateCreatedIdx {
			values[i] = &dateCreated
		} else {
			values[i] = new(sql.RawBytes)
		}
	}

	if err := rows.Scan(values...); err != nil {
		return nil, fmt.Errorf("failed to scan post data: %w", err)
	}

	rowMap := make(map[string]interface{})
	for i, colName := range cols {
		if i == dateCreatedIdx {
			continue
		}
		val := *(values[i].(*sql.RawBytes))
		if val != nil {
			rowMap[colName] = string(val)
		}
	}

	domain, _ := GetGlobalSetting("domain", db)

	var post Entities.Post
	if val, ok := rowMap["id"]; ok {
		post.Id, _ = strconv.Atoi(val.(string))
	}
	if val, ok := rowMap["topic_id"]; ok {
		post.TopicId, _ = strconv.Atoi(val.(string))
	}
	if val, ok := rowMap["author_user_id"]; ok {
		post.AuthorUserId, _ = strconv.Atoi(val.(string))
	}
	if val, ok := rowMap["username"]; ok {
		post.AuthorUserName = val.(string)
	}
	post.DateCreated = dateCreated
	if val, ok := rowMap["content"]; ok {
		post.Content = val.(string)
		post.ContentHtml = ProcessHideBlocks(LinkifyURLs(ResolveNPCPlaceholders(ParseBBCode(post.Content), db), domain, db), userID, post.TopicId, db)
	}
	if val, ok := rowMap["use_character_profile"]; ok {
		post.UseCharacterProfile, _ = strconv.ParseBool(val.(string))
	}
	if val, ok := rowMap["is_gm_post"]; ok {
		b, _ := strconv.ParseBool(val.(string))
		post.IsGmPost = &b
	}

	if post.UseCharacterProfile {
		var charProfile Entities.CharacterProfile
		if id, ok := rowMap["character_profile_id"]; ok {
			charProfile.Id, _ = strconv.Atoi(id.(string))
		}
		if id, ok := rowMap["character_id"]; ok {
			charID, _ := strconv.Atoi(id.(string))
			charProfile.CharacterId = &charID
		}
		if name, ok := rowMap["character_name"]; ok {
			charProfile.CharacterName = name.(string)
		}
		if avatar, ok := rowMap["character_avatar"]; ok {
			avatarStr := avatar.(string)
			charProfile.Avatar = &avatarStr
		}
		if maskName, ok := rowMap["mask_name"]; ok {
			maskNameStr := maskName.(string)
			charProfile.MaskName = &maskNameStr
		}
		if isMask, ok := rowMap["is_mask"]; ok {
			isMaskBool, _ := strconv.ParseBool(isMask.(string))
			charProfile.IsMask = &isMaskBool
		}
		if sig, ok := rowMap["character_signature"]; ok {
			sigStr := sig.(string)
			sigHtml := LinkifyURLs(ParseBBCode(sigStr), domain, db)
			charProfile.Signature = &sigStr
			charProfile.SignatureHtml = &sigHtml
		}

		customFields := RenderProfileFields(customConfig, rowMap)
		charProfile.CustomFields.CustomFields = customFields
		charProfile.CustomFields.FieldConfig = customConfig
		charProfile.Factions = []Entities.Faction{}
		if charProfile.CharacterId != nil {
			if factions, err := GetProfileFactions(*charProfile.CharacterId, db); err == nil {
				charProfile.Factions = factions
			}
		}
		post.CharacterProfile = &charProfile
	} else {
		var userProfile Entities.UserProfile
		userProfile.UserId = post.AuthorUserId
		if username, ok := rowMap["username"]; ok {
			userProfile.UserName = username.(string)
		}
		if avatar, ok := rowMap["avatar"]; ok {
			userProfile.Avatar = avatar.(string)
		}
		if v, ok := rowMap["total_posts"]; ok {
			userProfile.TotalPosts, _ = strconv.Atoi(v.(string))
		}
		if v, ok := rowMap["total_general_posts"]; ok {
			userProfile.TotalGeneralPosts, _ = strconv.Atoi(v.(string))
		}
		if v, ok := rowMap["currency_amount"]; ok {
			amount, _ := strconv.Atoi(v.(string))
			userProfile.CurrencyAmount = &amount
		}
		if sig, ok := rowMap["user_signature"]; ok {
			sigStr := sig.(string)
			sigHtml := LinkifyURLs(ParseBBCode(sigStr), domain, db)
			userProfile.Signature = &sigStr
			userProfile.SignatureHtml = &sigHtml
		}
		post.UserProfile = &userProfile
	}

	return &post, nil
}

// OpeningPostSQL is a SELECT expression (posts alias p, topics alias t) that is 1 when p is
// the opening post of a general or lore topic. Opening posts are deleted only with their topic.
var OpeningPostSQL = fmt.Sprintf(
	"(t.type IN (%d, %d) AND p.id = (SELECT MIN(op.id) FROM posts op WHERE op.topic_id = p.topic_id AND COALESCE(op.is_deleted, 0) != 1))",
	Entities.GeneralTopic, Entities.LoreTopic,
)

// CanDeletePost reports whether userID may delete a post by authorID in subforumID.
// Opening posts are never deletable on their own.
func CanDeletePost(userID, authorID, subforumID int, isOpeningPost bool, db *sql.DB) bool {
	if userID == 0 || isOpeningPost {
		return false
	}
	permission := fmt.Sprintf("subforum_delete_others_post:%d", subforumID)
	if userID == authorID {
		permission = fmt.Sprintf("subforum_delete_own_post:%d", subforumID)
	}
	ok, err := HasPermission(userID, permission, db)
	return err == nil && ok
}
