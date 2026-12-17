package Services

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// A component's custom templates are named designs (custom_template_designs); every save of a design
// adds a numbered version (custom_templates). At most one version per component is published.

const frontendTemplateListPageSize = 50

var ErrTemplateDesignNotFound = errors.New("template design not found")

// FrontendTemplateDesign is one named custom template of a component, as listed on the component's page.
type FrontendTemplateDesign struct {
	ID               int
	Name             string
	VersionCount     int
	LastSavedAt      *time.Time // nil when no version has a save time (only versions saved before versioning)
	PublishedVersion int        // version number of the published version, 0 when none of its versions is live
}

// FrontendTemplateVersion is one saved version of a design.
type FrontendTemplateVersion struct {
	ID            int
	VersionNumber int
	Note          string
	SavedAt       *time.Time // nil for versions saved before versioning
	IsActive      bool
}

// FrontendTemplateVersionDetail is a version with its text and the design and component it belongs to.
type FrontendTemplateVersionDetail struct {
	FrontendTemplateVersion
	Text       string
	DesignID   int
	DesignName string
	Component  FrontendComponent
}

// FrontendTemplateDesignInfo identifies a design and its component.
type FrontendTemplateDesignInfo struct {
	ID        int
	Name      string
	Component FrontendComponent
}

// ListFrontendTemplateDesigns returns one page of comp's designs, most recently saved first, and whether more follow.
func ListFrontendTemplateDesigns(db *sql.DB, comp FrontendComponent, page int) ([]FrontendTemplateDesign, bool, error) {
	if page < 1 {
		page = 1
	}
	rows, err := db.Query(`
		SELECT d.id, d.name, COUNT(v.id), MAX(v.created_at),
		       COALESCE(MAX(CASE WHEN v.is_active = 1 THEN v.version_number END), 0)
		FROM custom_template_designs d
		LEFT JOIN custom_templates v ON v.design_id = d.id
		WHERE d.template_file_name = ?
		GROUP BY d.id, d.name
		ORDER BY COALESCE(MAX(v.id), 0) DESC, d.id DESC
		LIMIT ? OFFSET ?`,
		comp.TemplatePath, frontendTemplateListPageSize+1, (page-1)*frontendTemplateListPageSize)
	if err != nil {
		return nil, false, fmt.Errorf("loading template designs of %s: %w", comp.Name, err)
	}
	defer rows.Close()

	designs := []FrontendTemplateDesign{}
	for rows.Next() {
		var d FrontendTemplateDesign
		var lastSaved sql.NullTime
		if err := rows.Scan(&d.ID, &d.Name, &d.VersionCount, &lastSaved, &d.PublishedVersion); err != nil {
			return nil, false, fmt.Errorf("scanning template design of %s: %w", comp.Name, err)
		}
		if lastSaved.Valid {
			d.LastSavedAt = &lastSaved.Time
		}
		designs = append(designs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("loading template designs of %s: %w", comp.Name, err)
	}
	return trimPage(designs)
}

// GetFrontendTemplateDesign returns a design's name and component.
func GetFrontendTemplateDesign(db *sql.DB, id int) (FrontendTemplateDesignInfo, error) {
	var info FrontendTemplateDesignInfo
	var templatePath string
	err := db.QueryRow("SELECT id, name, template_file_name FROM custom_template_designs WHERE id = ?", id).
		Scan(&info.ID, &info.Name, &templatePath)
	if err == sql.ErrNoRows {
		return info, ErrTemplateDesignNotFound
	}
	if err != nil {
		return info, fmt.Errorf("loading template design %d: %w", id, err)
	}
	comp, ok := findFrontendComponentByTemplatePath(templatePath)
	if !ok {
		return info, ErrTemplateDesignNotFound
	}
	info.Component = comp
	return info, nil
}

// ListFrontendTemplateVersions returns one page of a design's versions, newest first, and whether more follow.
func ListFrontendTemplateVersions(db *sql.DB, designID, page int) ([]FrontendTemplateVersion, bool, error) {
	if page < 1 {
		page = 1
	}
	rows, err := db.Query(`
		SELECT id, version_number, name, created_at, is_active
		FROM custom_templates
		WHERE design_id = ?
		ORDER BY version_number DESC, id DESC
		LIMIT ? OFFSET ?`,
		designID, frontendTemplateListPageSize+1, (page-1)*frontendTemplateListPageSize)
	if err != nil {
		return nil, false, fmt.Errorf("loading versions of template design %d: %w", designID, err)
	}
	defer rows.Close()

	versions := []FrontendTemplateVersion{}
	for rows.Next() {
		v, err := scanFrontendTemplateVersion(rows.Scan, nil)
		if err != nil {
			return nil, false, fmt.Errorf("scanning version of template design %d: %w", designID, err)
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("loading versions of template design %d: %w", designID, err)
	}
	return trimPage(versions)
}

// GetFrontendTemplateVersionDetail returns a version with its text, design and component.
func GetFrontendTemplateVersionDetail(db *sql.DB, id int) (FrontendTemplateVersionDetail, error) {
	var d FrontendTemplateVersionDetail
	var text sql.NullString
	var templatePath string
	row := db.QueryRow(`
		SELECT v.id, v.version_number, v.name, v.created_at, v.is_active, v.template_text, d.id, d.name, d.template_file_name
		FROM custom_templates v
		JOIN custom_template_designs d ON d.id = v.design_id
		WHERE v.id = ?`, id)
	v, err := scanFrontendTemplateVersion(row.Scan, []any{&text, &d.DesignID, &d.DesignName, &templatePath})
	if err == sql.ErrNoRows {
		return d, ErrTemplateVersionNotFound
	}
	if err != nil {
		return d, fmt.Errorf("loading template version %d: %w", id, err)
	}
	comp, ok := findFrontendComponentByTemplatePath(templatePath)
	if !ok {
		return d, ErrTemplateVersionNotFound
	}
	d.FrontendTemplateVersion = v
	d.Text = text.String
	d.Component = comp
	return d, nil
}

// CreateFrontendTemplateDesign creates a named design of comp with text as its version 1.
// It does not change the live site.
func CreateFrontendTemplateDesign(db *sql.DB, comp FrontendComponent, name, note, text string) (designID, versionID int64, err error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, 0, fmt.Errorf("starting creation of a %s template: %w", comp.Name, err)
	}
	defer tx.Rollback() // no-op after commit

	res, err := tx.Exec("INSERT INTO custom_template_designs (template_file_name, name) VALUES (?, ?)", comp.TemplatePath, name)
	if err != nil {
		return 0, 0, fmt.Errorf("inserting %s template %q: %w", comp.Name, name, err)
	}
	if designID, err = res.LastInsertId(); err != nil {
		return 0, 0, fmt.Errorf("reading new template design id: %w", err)
	}
	if versionID, err = insertFrontendTemplateVersion(tx, comp, int(designID), 1, note, text); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("committing creation of %s template %q: %w", comp.Name, name, err)
	}
	return designID, versionID, nil
}

// SavedFrontendTemplateVersion is the result of a save: the version holding the text and whether the save added it.
type SavedFrontendTemplateVersion struct {
	ID            int64
	VersionNumber int
	Created       bool
}

// SaveFrontendTemplateVersion adds text as the next version of a design.
// When text and note equal the latest version's, nothing is added and the latest version is
// returned with Created = false. It never changes the live site.
func SaveFrontendTemplateVersion(db *sql.DB, designID int, note, text string) (SavedFrontendTemplateVersion, error) {
	var saved SavedFrontendTemplateVersion
	tx, err := db.Begin()
	if err != nil {
		return saved, fmt.Errorf("starting save of template design %d: %w", designID, err)
	}
	defer tx.Rollback() // no-op after commit

	// Locking the design row serializes concurrent saves, so version numbers stay unique.
	var templatePath string
	err = tx.QueryRow("SELECT template_file_name FROM custom_template_designs WHERE id = ? FOR UPDATE", designID).Scan(&templatePath)
	if err == sql.ErrNoRows {
		return saved, ErrTemplateDesignNotFound
	}
	if err != nil {
		return saved, fmt.Errorf("loading template design %d: %w", designID, err)
	}
	comp, ok := findFrontendComponentByTemplatePath(templatePath)
	if !ok {
		return saved, ErrTemplateDesignNotFound
	}

	var latestID int64
	var latestNumber int
	var latestNote string
	var latestText sql.NullString
	err = tx.QueryRow(
		"SELECT id, version_number, name, template_text FROM custom_templates WHERE design_id = ? ORDER BY version_number DESC, id DESC LIMIT 1",
		designID,
	).Scan(&latestID, &latestNumber, &latestNote, &latestText)
	if err != nil && err != sql.ErrNoRows {
		return saved, fmt.Errorf("loading latest version of template design %d: %w", designID, err)
	}
	if err == nil && latestText.String == text && latestNote == note {
		return SavedFrontendTemplateVersion{ID: latestID, VersionNumber: latestNumber}, nil
	}

	saved = SavedFrontendTemplateVersion{VersionNumber: latestNumber + 1, Created: true}
	if saved.ID, err = insertFrontendTemplateVersion(tx, comp, designID, saved.VersionNumber, note, text); err != nil {
		return SavedFrontendTemplateVersion{}, err
	}
	if err := tx.Commit(); err != nil {
		return SavedFrontendTemplateVersion{}, fmt.Errorf("committing save of template design %d: %w", designID, err)
	}
	return saved, nil
}

// RenameFrontendTemplateDesign changes a design's name. Renaming to the current name is a no-op.
func RenameFrontendTemplateDesign(db *sql.DB, id int, name string) error {
	res, err := db.Exec("UPDATE custom_template_designs SET name = ? WHERE id = ?", name, id)
	if err != nil {
		return fmt.Errorf("renaming template design %d: %w", id, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("renaming template design %d: %w", id, err)
	} else if n == 0 {
		if _, err := GetFrontendTemplateDesign(db, id); err != nil {
			return err // ErrTemplateDesignNotFound, or the same name (MariaDB reports 0 changed rows)
		}
	}
	return nil
}

// InitCustomTemplateDesigns groups versions saved before templates had versions: each component's rows
// with the same name become one design, numbered by id, and the name moves from the rows to the design.
// Only touches rows without a design, so running it again changes nothing.
func InitCustomTemplateDesigns(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting template design grouping: %w", err)
	}
	defer tx.Rollback() // no-op after commit

	var lastDesignID int
	if err := tx.QueryRow("SELECT COALESCE(MAX(id), 0) FROM custom_template_designs").Scan(&lastDesignID); err != nil {
		return fmt.Errorf("loading last template design id: %w", err)
	}
	res, err := tx.Exec(`
		INSERT INTO custom_template_designs (template_file_name, name)
		SELECT template_file_name, name FROM custom_templates WHERE design_id IS NULL
		GROUP BY template_file_name, name ORDER BY MIN(id)`)
	if err != nil {
		return fmt.Errorf("creating designs for ungrouped templates: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("counting designs for ungrouped templates: %w", err)
	} else if n == 0 {
		return nil // nothing to group
	}
	// The explicit COLLATE lets the join work when the two tables' collations differ, as in
	// imported forums whose old tables keep theirs while newer tables take the database default.
	if _, err := tx.Exec(`
		UPDATE custom_templates t
		JOIN custom_template_designs d
		  ON d.template_file_name = t.template_file_name COLLATE utf8mb4_unicode_ci
		 AND d.name = t.name COLLATE utf8mb4_unicode_ci
		 AND d.id > ?
		SET t.design_id = d.id
		WHERE t.design_id IS NULL`, lastDesignID); err != nil {
		return fmt.Errorf("linking ungrouped templates to designs: %w", err)
	}
	if _, err := tx.Exec(`
		UPDATE custom_templates t
		JOIN (SELECT id, ROW_NUMBER() OVER (PARTITION BY design_id ORDER BY id) AS n
		      FROM custom_templates WHERE design_id > ?) r ON r.id = t.id
		SET t.version_number = r.n, t.name = ''`, lastDesignID); err != nil {
		return fmt.Errorf("numbering grouped template versions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing template design grouping: %w", err)
	}
	return nil
}

func insertFrontendTemplateVersion(tx *sql.Tx, comp FrontendComponent, designID, number int, note, text string) (int64, error) {
	res, err := tx.Exec(
		`INSERT INTO custom_templates (name, template_file_name, template_text, is_active, design_id, version_number, created_at)
		 VALUES (?, ?, ?, 0, ?, ?, NOW())`,
		note, comp.TemplatePath, text, designID, number,
	)
	if err != nil {
		return 0, fmt.Errorf("inserting version %d of template design %d: %w", number, designID, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("reading new template version id: %w", err)
	}
	return id, nil
}

// scanFrontendTemplateVersion scans id, version_number, name, created_at, is_active, then extra.
func scanFrontendTemplateVersion(scan func(...any) error, extra []any) (FrontendTemplateVersion, error) {
	var v FrontendTemplateVersion
	var savedAt sql.NullTime
	if err := scan(append([]any{&v.ID, &v.VersionNumber, &v.Note, &savedAt, &v.IsActive}, extra...)...); err != nil {
		return v, err
	}
	if savedAt.Valid {
		v.SavedAt = &savedAt.Time
	}
	return v, nil
}

// trimPage drops the look-ahead row fetched to tell whether another page follows.
func trimPage[T any](items []T) ([]T, bool, error) {
	if len(items) > frontendTemplateListPageSize {
		return items[:frontendTemplateListPageSize], true, nil
	}
	return items, false, nil
}
