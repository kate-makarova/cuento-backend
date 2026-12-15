package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

type frontendComponentResponse struct {
	Name                string `json:"name"`
	TemplatePath        string `json:"template_path"`
	DefaultTemplatePath string `json:"default_template_path"`
	Description         string `json:"description"`
	Active              bool   `json:"active"`
}

func abortTemplateRequest(c *gin.Context, code int, message string) {
	Middlewares.Fail(c, code, message)
	c.Abort()
}

// componentFromPath resolves the *name route parameter to a known component, aborting with 404 otherwise.
func componentFromPath(c *gin.Context) (Services.FrontendComponent, bool) {
	name := strings.TrimPrefix(c.Param("name"), "/")
	comp, ok := Services.FindFrontendComponent(name)
	if !ok {
		abortTemplateRequest(c, http.StatusNotFound, "Unknown component: "+name)
	}
	return comp, ok
}

func GetFrontendComponents(c *gin.Context, db *sql.DB) {
	active, err := Services.ActiveFrontendTemplatePaths(db)
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load custom templates")
		return
	}

	localizer := Services.NewLocalizer(db, Services.GetUserLanguage(Services.GetUserIdFromContext(c), db))
	result := make([]frontendComponentResponse, len(Services.FrontendComponents))
	for i, comp := range Services.FrontendComponents {
		result[i] = frontendComponentResponse{
			Name:                comp.Name,
			TemplatePath:        comp.TemplatePath,
			DefaultTemplatePath: comp.DefaultPath,
			Description:         Services.T(localizer, comp.DescriptionKey),
			Active:              active[comp.TemplatePath],
		}
	}
	c.JSON(http.StatusOK, result)
}

type frontendTemplateDesignResponse struct {
	ID               int    `json:"id"`
	Name             string `json:"name"`
	VersionCount     int    `json:"version_count"`
	LastSaved        string `json:"last_saved"` // localized; empty when unknown
	PublishedVersion int    `json:"published_version"`
}

type frontendTemplateVersionResponse struct {
	ID            int    `json:"id"`
	VersionNumber int    `json:"version_number"`
	Note          string `json:"note"`
	SavedAt       string `json:"saved_at"` // localized; empty for versions saved before versioning
	IsActive      bool   `json:"is_active"`
}

const maxTemplateNameLength = 255

// templateName trims a design name or version note and checks its length; required names must not be empty.
func templateName(c *gin.Context, value, field string, required bool) (string, bool) {
	value = strings.TrimSpace(value)
	if (required && value == "") || utf8.RuneCountInString(value) > maxTemplateNameLength {
		abortTemplateRequest(c, http.StatusBadRequest, fmt.Sprintf("%s must be 1 to %d characters", field, maxTemplateNameLength))
		return "", false
	}
	return value, true
}

func localizedTimeOrEmpty(c *gin.Context, t *time.Time) string {
	if t == nil {
		return ""
	}
	return Services.LocalizeTime(c, *t)
}

func versionResponse(c *gin.Context, v Services.FrontendTemplateVersion) frontendTemplateVersionResponse {
	return frontendTemplateVersionResponse{
		ID:            v.ID,
		VersionNumber: v.VersionNumber,
		Note:          v.Note,
		SavedAt:       localizedTimeOrEmpty(c, v.SavedAt),
		IsActive:      v.IsActive,
	}
}

// failTemplateLookup answers a missing design or version with 404 and anything else with 500.
func failTemplateLookup(c *gin.Context, err error, message string) {
	if errors.Is(err, Services.ErrTemplateDesignNotFound) {
		abortTemplateRequest(c, http.StatusNotFound, "Template not found")
		return
	}
	if errors.Is(err, Services.ErrTemplateVersionNotFound) {
		abortTemplateRequest(c, http.StatusNotFound, "Template version not found")
		return
	}
	abortTemplateRequest(c, http.StatusInternalServerError, message)
}

// GetFrontendTemplateDesigns lists one page of a component's named templates.
func GetFrontendTemplateDesigns(c *gin.Context, db *sql.DB) {
	comp, ok := componentFromPath(c)
	if !ok {
		return
	}
	designs, hasMore, err := Services.ListFrontendTemplateDesigns(db, comp, pageQuery(c))
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load templates")
		return
	}
	active, err := Services.ActiveFrontendTemplatePaths(db)
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load templates")
		return
	}
	result := make([]frontendTemplateDesignResponse, len(designs))
	for i, d := range designs {
		result[i] = frontendTemplateDesignResponse{
			ID:               d.ID,
			Name:             d.Name,
			VersionCount:     d.VersionCount,
			LastSaved:        localizedTimeOrEmpty(c, d.LastSavedAt),
			PublishedVersion: d.PublishedVersion,
		}
	}
	// has_published covers every page, so the page can offer Unpublish whichever templates it has loaded.
	c.JSON(http.StatusOK, gin.H{"designs": result, "has_more": hasMore, "has_published": active[comp.TemplatePath]})
}

// GetFrontendTemplateDesignVersions returns a named template and one page of its versions.
func GetFrontendTemplateDesignVersions(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	design, err := Services.GetFrontendTemplateDesign(db, id)
	if err != nil {
		failTemplateLookup(c, err, "Failed to load template")
		return
	}
	versions, hasMore, err := Services.ListFrontendTemplateVersions(db, id, pageQuery(c))
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load template versions")
		return
	}
	result := make([]frontendTemplateVersionResponse, len(versions))
	for i, v := range versions {
		result[i] = versionResponse(c, v)
	}
	c.JSON(http.StatusOK, gin.H{
		"id":             design.ID,
		"name":           design.Name,
		"component_name": design.Component.Name,
		"versions":       result,
		"has_more":       hasMore,
	})
}

// GetFrontendComponentVersion returns one saved version with its text and the template it belongs to.
func GetFrontendComponentVersion(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	v, err := Services.GetFrontendTemplateVersionDetail(db, id)
	if err != nil {
		failTemplateLookup(c, err, "Failed to load template version")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":             v.ID,
		"version_number": v.VersionNumber,
		"note":           v.Note,
		"saved_at":       localizedTimeOrEmpty(c, v.SavedAt),
		"is_active":      v.IsActive,
		"template_text":  v.Text,
		"design_id":      v.DesignID,
		"design_name":    v.DesignName,
		"component_name": v.Component.Name,
	})
}

type createTemplateDesignRequest struct {
	ComponentName string `json:"component_name" binding:"required"`
	Name          string `json:"name"           binding:"required"`
	Note          string `json:"note"`
	Content       string `json:"content"        binding:"required"`
}

// CreateFrontendTemplateDesign creates a named template with its content as version 1. The live site is unchanged.
func CreateFrontendTemplateDesign(c *gin.Context, db *sql.DB) {
	var req createTemplateDesignRequest
	if !bindJSON(c, &req) {
		return
	}
	comp, ok := Services.FindFrontendComponent(req.ComponentName)
	if !ok {
		abortTemplateRequest(c, http.StatusNotFound, "Unknown component: "+req.ComponentName)
		return
	}
	name, ok := templateName(c, req.Name, "Template name", true)
	if !ok {
		return
	}
	note, ok := templateName(c, req.Note, "Version note", false)
	if !ok {
		return
	}
	designID, versionID, err := Services.CreateFrontendTemplateDesign(db, comp, name, note, Services.SanitizeTemplate(req.Content))
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to create template")
		return
	}
	c.JSON(http.StatusOK, gin.H{"design_id": designID, "id": versionID, "version_number": 1})
}

type saveTemplateVersionRequest struct {
	DesignID int    `json:"design_id" binding:"required"`
	Note     string `json:"note"`
	Content  string `json:"content"   binding:"required"`
}

// SaveFrontendComponentTemplate adds the content as the next version of a named template.
// Saving the same content and note as the latest version adds nothing (created = false).
// The live site is unchanged until a version is published.
func SaveFrontendComponentTemplate(c *gin.Context, db *sql.DB) {
	var req saveTemplateVersionRequest
	if !bindJSON(c, &req) {
		return
	}
	note, ok := templateName(c, req.Note, "Version note", false)
	if !ok {
		return
	}
	saved, err := Services.SaveFrontendTemplateVersion(db, req.DesignID, note, Services.SanitizeTemplate(req.Content))
	if err != nil {
		failTemplateLookup(c, err, "Failed to save template")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": saved.ID, "version_number": saved.VersionNumber, "created": saved.Created})
}

type renameTemplateDesignRequest struct {
	Name string `json:"name" binding:"required"`
}

// RenameFrontendTemplateDesign changes a named template's name. Idempotent.
func RenameFrontendTemplateDesign(c *gin.Context, db *sql.DB) {
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var req renameTemplateDesignRequest
	if !bindJSON(c, &req) {
		return
	}
	name, ok := templateName(c, req.Name, "Template name", true)
	if !ok {
		return
	}
	if err := Services.RenameFrontendTemplateDesign(db, id, name); err != nil {
		failTemplateLookup(c, err, "Failed to rename template")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "name": name})
}

// PublishFrontendComponentTemplate makes a saved version the live template; visitors get it on their next page load.
func PublishFrontendComponentTemplate(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		abortTemplateRequest(c, http.StatusBadRequest, "Invalid template ID")
		return
	}

	comp, err := Services.PublishFrontendTemplateVersion(db, id)
	if errors.Is(err, Services.ErrTemplateVersionNotFound) {
		abortTemplateRequest(c, http.StatusNotFound, "Template version not found")
		return
	}
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to publish template")
		return
	}
	c.JSON(http.StatusOK, gin.H{"published": comp.TemplatePath})
}

// UnpublishFrontendComponentTemplate reverts a component to its default template.
func UnpublishFrontendComponentTemplate(c *gin.Context, db *sql.DB) {
	comp, ok := componentFromPath(c)
	if !ok {
		return
	}
	if err := Services.UnpublishFrontendTemplate(db, comp); err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to unpublish template")
		return
	}
	c.JSON(http.StatusOK, gin.H{"unpublished": comp.Name})
}

// GetRuntimeTemplatesScript serves the published templates as a script the frontend loads before it starts.
// Public: every visitor needs it. Cached briefly, then revalidated in the background, so a page load
// never waits for it once the browser has a copy.
func GetRuntimeTemplatesScript(c *gin.Context, db *sql.DB) {
	script, err := Services.GetRuntimeTemplatesScript(db)
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load custom templates")
		return
	}

	serveCachedPayload(c, script, "text/javascript; charset=utf-8")
}
