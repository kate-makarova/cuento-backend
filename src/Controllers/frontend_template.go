package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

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
	_ = c.Error(&Middlewares.AppError{Code: code, Message: message})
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

	localizer := Services.NewLocalizer(Services.GetUserLanguage(Services.GetUserIdFromContext(c), db))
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

func GetFrontendComponentVersion(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		abortTemplateRequest(c, http.StatusBadRequest, "Invalid template ID")
		return
	}

	var v struct {
		Id               int    `json:"id"`
		Name             string `json:"name"`
		TemplateFileName string `json:"template_file_name"`
		TemplateText     string `json:"template_text"`
		IsActive         bool   `json:"is_active"`
	}
	err = db.QueryRow(
		"SELECT id, name, template_file_name, COALESCE(template_text, ''), is_active FROM custom_templates WHERE id = ?", id,
	).Scan(&v.Id, &v.Name, &v.TemplateFileName, &v.TemplateText, &v.IsActive)
	if err == sql.ErrNoRows {
		abortTemplateRequest(c, http.StatusNotFound, "Template version not found")
		return
	}
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load template version")
		return
	}
	c.JSON(http.StatusOK, v)
}

type CustomTemplateVersion struct {
	Id               int    `json:"id"`
	Name             string `json:"name"`
	TemplateFileName string `json:"template_file_name"`
	IsActive         bool   `json:"is_active"`
}

func GetFrontendComponentVersions(c *gin.Context, db *sql.DB) {
	comp, ok := componentFromPath(c)
	if !ok {
		return
	}

	rows, err := db.Query(
		"SELECT id, name, template_file_name, is_active FROM custom_templates WHERE template_file_name = ? ORDER BY id DESC",
		comp.TemplatePath,
	)
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load template versions")
		return
	}
	defer rows.Close()

	versions := []CustomTemplateVersion{}
	for rows.Next() {
		var v CustomTemplateVersion
		if err := rows.Scan(&v.Id, &v.Name, &v.TemplateFileName, &v.IsActive); err != nil {
			abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load template versions")
			return
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to load template versions")
		return
	}
	c.JSON(http.StatusOK, versions)
}

type saveComponentTemplateRequest struct {
	ID            *int   `json:"id"`
	ComponentName string `json:"component_name" binding:"required"`
	Name          string `json:"name"           binding:"required"`
	Content       string `json:"content"        binding:"required"`
}

// SaveFrontendComponentTemplate stores a template version. It never changes the live site:
// saving over the published version creates a new version (returned id differs from the request's).
func SaveFrontendComponentTemplate(c *gin.Context, db *sql.DB) {
	var req saveComponentTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abortTemplateRequest(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		return
	}
	comp, ok := Services.FindFrontendComponent(req.ComponentName)
	if !ok {
		abortTemplateRequest(c, http.StatusNotFound, "Unknown component: "+req.ComponentName)
		return
	}

	id, err := Services.SaveFrontendTemplateVersion(db, comp, req.ID, req.Name, Services.SanitizeTemplate(req.Content))
	if errors.Is(err, Services.ErrTemplateVersionNotFound) {
		abortTemplateRequest(c, http.StatusNotFound, "Template version not found")
		return
	}
	if err != nil {
		abortTemplateRequest(c, http.StatusInternalServerError, "Failed to save template")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "template_file_name": comp.TemplatePath})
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

	c.Header("Cache-Control", "public, max-age=60, stale-while-revalidate=86400")
	c.Header("ETag", script.ETag)
	c.Header("Vary", "Accept-Encoding")
	if c.GetHeader("If-None-Match") == script.ETag {
		c.Status(http.StatusNotModified)
		return
	}
	if strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
		c.Header("Content-Encoding", "gzip")
		c.Data(http.StatusOK, "text/javascript; charset=utf-8", script.Gzipped)
		return
	}
	c.Data(http.StatusOK, "text/javascript; charset=utf-8", script.Body)
}
