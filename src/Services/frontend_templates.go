package Services

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// FrontendComponent is an Angular component whose template an admin can replace.
// The frontend compiles the replacement in the browser (see runtime-templates.ts).
type FrontendComponent struct {
	Key            string // key in the runtime templates script; must match the frontend registry
	Name           string // component directory, used in admin URLs
	TemplatePath   string // identifies the component's rows in custom_templates.template_file_name
	DefaultPath    string // the default template in the frontend repo, shown in the admin
	DescriptionKey string
}

// FrontendComponents is the authoritative list of overridable components.
var FrontendComponents = []FrontendComponent{
	{
		Key:            "header",
		Name:           "src/app/components/header",
		TemplatePath:   "src/app/components/header/header.custom.component.html",
		DefaultPath:    "src/app/components/header/header.component.html",
		DescriptionKey: "frontend_component.src_app_components_header.description",
	},
	{
		Key:            "category",
		Name:           "src/app/components/category",
		TemplatePath:   "src/app/components/category/category.custom.component.html",
		DefaultPath:    "src/app/components/category/category.component.html",
		DescriptionKey: "frontend_component.src_app_components_category.description",
	},
	{
		Key:            "footer-statistics",
		Name:           "src/app/components/footer-statistics",
		TemplatePath:   "src/app/components/footer-statistics/footer-statistics.custom.component.html",
		DefaultPath:    "src/app/components/footer-statistics/footer-statistics.component.html",
		DescriptionKey: "frontend_component.src_app_components_footer_statistics.description",
	},
	{
		Key:            "episode-header",
		Name:           "src/app/components/episode-header",
		TemplatePath:   "src/app/components/episode-header/episode-header.custom.component.html",
		DefaultPath:    "src/app/components/episode-header/episode-header.component.html",
		DescriptionKey: "frontend_component.src_app_components_episode_header.description",
	},
	{
		Key:            "character-sheet-header",
		Name:           "src/app/components/character-sheet-header",
		TemplatePath:   "src/app/components/character-sheet-header/character-sheet-header.custom.component.html",
		DefaultPath:    "src/app/components/character-sheet-header/character-sheet-header.component.html",
		DescriptionKey: "frontend_component.src_app_components_character_sheet_header.description",
	},
	{
		Key:            "wanted-character-header",
		Name:           "src/app/components/wanted-character-header",
		TemplatePath:   "src/app/components/wanted-character-header/wanted-character-header.custom.component.html",
		DefaultPath:    "src/app/components/wanted-character-header/wanted-character-header.component.html",
		DescriptionKey: "frontend_component.src_app_components_wanted_character_header.description",
	},
	{
		Key:            "wanted-character-card",
		Name:           "src/app/components/wanted-character-card",
		TemplatePath:   "src/app/components/wanted-character-card/wanted-character-card.custom.component.html",
		DefaultPath:    "src/app/components/wanted-character-card/wanted-character-card.component.html",
		DescriptionKey: "frontend_component.src_app_components_wanted_character_card.description",
	},
}

// ErrTemplateVersionNotFound is returned when a custom_templates row does not exist.
var ErrTemplateVersionNotFound = errors.New("template version not found")

func FindFrontendComponent(name string) (FrontendComponent, bool) {
	for _, comp := range FrontendComponents {
		if comp.Name == name {
			return comp, true
		}
	}
	return FrontendComponent{}, false
}

func findFrontendComponentByTemplatePath(templatePath string) (FrontendComponent, bool) {
	for _, comp := range FrontendComponents {
		if comp.TemplatePath == templatePath {
			return comp, true
		}
	}
	return FrontendComponent{}, false
}

// ActiveFrontendTemplatePaths returns the template paths that have a published version.
func ActiveFrontendTemplatePaths(db *sql.DB) (map[string]bool, error) {
	rows, err := db.Query("SELECT DISTINCT template_file_name FROM custom_templates WHERE is_active = 1")
	if err != nil {
		return nil, fmt.Errorf("loading active templates: %w", err)
	}
	defer rows.Close()

	active := map[string]bool{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("scanning active template: %w", err)
		}
		active[path] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("loading active templates: %w", err)
	}
	return active, nil
}

// SaveFrontendTemplateVersion stores text as version id of comp, or as a new version when id is nil.
// Saving over the published version also creates a new version: the live template only changes on publish.
func SaveFrontendTemplateVersion(db *sql.DB, comp FrontendComponent, id *int, name, text string) (int64, error) {
	if id != nil {
		var isActive bool
		err := db.QueryRow(
			"SELECT is_active FROM custom_templates WHERE id = ? AND template_file_name = ?", *id, comp.TemplatePath,
		).Scan(&isActive)
		if err == sql.ErrNoRows {
			return 0, ErrTemplateVersionNotFound
		}
		if err != nil {
			return 0, fmt.Errorf("loading template version %d: %w", *id, err)
		}
		if !isActive {
			if _, err := db.Exec(
				"UPDATE custom_templates SET name = ?, template_text = ? WHERE id = ?", name, text, *id,
			); err != nil {
				return 0, fmt.Errorf("updating template version %d: %w", *id, err)
			}
			return int64(*id), nil
		}
	}

	res, err := db.Exec(
		"INSERT INTO custom_templates (name, template_file_name, template_text, is_active) VALUES (?, ?, ?, 0)",
		name, comp.TemplatePath, text,
	)
	if err != nil {
		return 0, fmt.Errorf("inserting template version for %s: %w", comp.Name, err)
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("reading new template version id: %w", err)
	}
	return newID, nil
}

// PublishFrontendTemplateVersion makes version id the live template of its component.
func PublishFrontendTemplateVersion(db *sql.DB, id int) (FrontendComponent, error) {
	var templatePath string
	err := db.QueryRow("SELECT template_file_name FROM custom_templates WHERE id = ?", id).Scan(&templatePath)
	if err == sql.ErrNoRows {
		return FrontendComponent{}, ErrTemplateVersionNotFound
	}
	if err != nil {
		return FrontendComponent{}, fmt.Errorf("loading template version %d: %w", id, err)
	}
	comp, ok := findFrontendComponentByTemplatePath(templatePath)
	if !ok {
		return FrontendComponent{}, fmt.Errorf("template version %d belongs to unknown component %q", id, templatePath)
	}

	tx, err := db.Begin()
	if err != nil {
		return FrontendComponent{}, fmt.Errorf("starting publish of template version %d: %w", id, err)
	}
	defer tx.Rollback() // no-op after commit
	if _, err := tx.Exec("UPDATE custom_templates SET is_active = 0 WHERE template_file_name = ?", templatePath); err != nil {
		return FrontendComponent{}, fmt.Errorf("deactivating versions of %s: %w", comp.Name, err)
	}
	if _, err := tx.Exec("UPDATE custom_templates SET is_active = 1 WHERE id = ?", id); err != nil {
		return FrontendComponent{}, fmt.Errorf("activating template version %d: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return FrontendComponent{}, fmt.Errorf("committing publish of template version %d: %w", id, err)
	}
	InvalidateRuntimeTemplatesScript()
	return comp, nil
}

// UnpublishFrontendTemplate reverts comp to its default template. Safe to call when nothing is published.
func UnpublishFrontendTemplate(db *sql.DB, comp FrontendComponent) error {
	if _, err := db.Exec("UPDATE custom_templates SET is_active = 0 WHERE template_file_name = ?", comp.TemplatePath); err != nil {
		return fmt.Errorf("unpublishing %s: %w", comp.Name, err)
	}
	InvalidateRuntimeTemplatesScript()
	return nil
}

// RuntimeTemplatesScript is the JavaScript that hands the published templates to the frontend.
type RuntimeTemplatesScript struct {
	Body    []byte
	Gzipped []byte
	ETag    string
}

var runtimeScriptCache struct {
	sync.Mutex
	script *RuntimeTemplatesScript
}

// GetRuntimeTemplatesScript returns the cached script, building it from the database on first use
// after a publish or unpublish.
func GetRuntimeTemplatesScript(db *sql.DB) (*RuntimeTemplatesScript, error) {
	runtimeScriptCache.Lock()
	defer runtimeScriptCache.Unlock()
	if runtimeScriptCache.script != nil {
		return runtimeScriptCache.script, nil
	}
	script, err := buildRuntimeTemplatesScript(db)
	if err != nil {
		return nil, err
	}
	runtimeScriptCache.script = script
	return script, nil
}

// InvalidateRuntimeTemplatesScript drops the cached script; the next request rebuilds it.
func InvalidateRuntimeTemplatesScript() {
	runtimeScriptCache.Lock()
	runtimeScriptCache.script = nil
	runtimeScriptCache.Unlock()
}

func buildRuntimeTemplatesScript(db *sql.DB) (*RuntimeTemplatesScript, error) {
	templates, err := publishedTemplatesByKey(db)
	if err != nil {
		return nil, err
	}
	// json.Marshal escapes <, >, & and U+2028/2029, so the JSON is a safe JavaScript literal.
	payload, err := json.Marshal(templates)
	if err != nil {
		return nil, fmt.Errorf("encoding runtime templates: %w", err)
	}
	body := []byte("window.__cuentoRuntimeTemplates=" + string(payload) + ";\n")

	var gz bytes.Buffer
	w, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("creating gzip writer: %w", err)
	}
	if _, err := w.Write(body); err != nil {
		return nil, fmt.Errorf("compressing runtime templates: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("compressing runtime templates: %w", err)
	}

	sum := sha256.Sum256(body)
	return &RuntimeTemplatesScript{Body: body, Gzipped: gz.Bytes(), ETag: `"` + hex.EncodeToString(sum[:16]) + `"`}, nil
}

func publishedTemplatesByKey(db *sql.DB) (map[string]string, error) {
	rows, err := db.Query("SELECT template_file_name, template_text FROM custom_templates WHERE is_active = 1")
	if err != nil {
		return nil, fmt.Errorf("loading published templates: %w", err)
	}
	defer rows.Close()

	templates := map[string]string{}
	for rows.Next() {
		var path string
		var text sql.NullString
		if err := rows.Scan(&path, &text); err != nil {
			return nil, fmt.Errorf("scanning published template: %w", err)
		}
		if comp, ok := findFrontendComponentByTemplatePath(path); ok && text.Valid {
			templates[comp.Key] = text.String
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("loading published templates: %w", err)
	}
	return templates, nil
}
