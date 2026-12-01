package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

type CharacterProfilePreviewRequest struct {
	CharacterID  *int                   `json:"character_id"` // nil for masks
	MaskName     *string                `json:"mask_name"`
	Avatar       *string                `json:"avatar"`
	Signature    string                 `json:"signature"`
	CustomFields map[string]interface{} `json:"custom_fields"`
}

func PreviewCharacterProfile(c *gin.Context, db *sql.DB) {
	var req CharacterProfilePreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: "Invalid request body: " + err.Error()})
		c.Abort()
		return
	}

	localizer := Services.NewLocalizer(Services.GetUserLocaleFromContext(c).Lang)
	profile, err := Services.BuildCharacterProfilePreview(Services.ProfilePreviewInput{
		CharacterID: req.CharacterID,
		MaskName:    req.MaskName,
		Avatar:      req.Avatar,
		Signature:   req.Signature,
		Values:      profileFieldContents(req.CustomFields),
	}, localizer, db)
	if errors.Is(err, sql.ErrNoRows) {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusNotFound, Message: "Character not found"})
		c.Abort()
		return
	}
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to build profile preview: " + err.Error()})
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, profile)
}

// profileFieldContents unwraps the {"field": {"content": value}} shape the edit form sends.
func profileFieldContents(customFields map[string]interface{}) map[string]interface{} {
	values := make(map[string]interface{}, len(customFields))
	for name, raw := range customFields {
		if m, ok := raw.(map[string]interface{}); ok {
			values[name] = m["content"]
		} else {
			values[name] = raw
		}
	}
	return values
}

// rejectProfileForbiddenTags aborts with 400 when a text field or the signature uses a
// tag that profiles don't allow. It returns true when the request was aborted.
func rejectProfileForbiddenTags(c *gin.Context, db *sql.DB, values map[string]interface{}, signature string) bool {
	bbErr, err := Services.FindProfileForbiddenTag(values, signature, db)
	if err != nil {
		_ = c.Error(&Middlewares.AppError{Code: http.StatusInternalServerError, Message: "Failed to check profile tags: " + err.Error()})
		c.Abort()
		return true
	}
	if bbErr == nil {
		return false
	}
	Services.LocalizeBBCodeError(bbErr, Services.NewLocalizer(Services.GetUserLocaleFromContext(c).Lang))
	_ = c.Error(&Middlewares.AppError{Code: http.StatusBadRequest, Message: bbErr.Message})
	c.Abort()
	return true
}

// jsonProfileFieldContents reads custom_fields from a profile update body.
func jsonProfileFieldContents(jsonMap map[string]interface{}) map[string]interface{} {
	customFields, _ := jsonMap["custom_fields"].(map[string]interface{})
	return profileFieldContents(customFields)
}

func jsonSignature(jsonMap map[string]interface{}) string {
	signature, _ := jsonMap["signature"].(string)
	return signature
}
