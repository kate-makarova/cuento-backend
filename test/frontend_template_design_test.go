package test

import (
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type designListResponse struct {
	Designs []struct {
		ID               int    `json:"id"`
		Name             string `json:"name"`
		VersionCount     int    `json:"version_count"`
		LastSaved        string `json:"last_saved"`
		PublishedVersion int    `json:"published_version"`
	} `json:"designs"`
	HasMore      bool `json:"has_more"`
	HasPublished bool `json:"has_published"`
}

type designVersionsResponse struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	ComponentName string `json:"component_name"`
	Versions      []struct {
		ID            int    `json:"id"`
		VersionNumber int    `json:"version_number"`
		Note          string `json:"note"`
		SavedAt       string `json:"saved_at"`
		IsActive      bool   `json:"is_active"`
	} `json:"versions"`
	HasMore bool `json:"has_more"`
}

// addVersion adds version number to a template (design) and returns its id.
func (f *fixture) addVersion(t *testing.T, templatePath string, designID, number int, note, text string, active bool) int {
	t.Helper()
	return f.insert(t, `INSERT INTO custom_templates (name, template_file_name, template_text, is_active, design_id, version_number, created_at)
		VALUES (?, ?, ?, ?, ?, ?, NOW())`, note, templatePath, text, active, designID, number)
}

func designsPath(component string, page int) string {
	return fmt.Sprintf("/admin/frontend-templates/designs/%s?page=%d", component, page)
}

func designVersionsPath(designID, page int) string {
	return fmt.Sprintf("/admin/frontend-templates/design/%d/versions?page=%d", designID, page)
}

func TestCreateFrontendTemplateDesign(t *testing.T) {
	const content = `<a href="/x">x</a>`
	long := strings.Repeat("я", 256)
	tests := []struct {
		name       string
		body       map[string]any
		wantStatus int
	}{
		{"creates the template with version 1", map[string]any{"component_name": headerComponent, "name": "  Winter  ", "note": "first try", "content": content}, http.StatusOK},
		{"note is optional", map[string]any{"component_name": headerComponent, "name": "Winter", "content": content}, http.StatusOK},
		{"unknown component", map[string]any{"component_name": "src/app/components/nope", "name": "Winter", "content": content}, http.StatusNotFound},
		{"blank name", map[string]any{"component_name": headerComponent, "name": "   ", "content": content}, http.StatusBadRequest},
		{"name too long", map[string]any{"component_name": headerComponent, "name": long, "content": content}, http.StatusBadRequest},
		{"note too long", map[string]any{"component_name": headerComponent, "name": "Winter", "note": long, "content": content}, http.StatusBadRequest},
		{"missing content", map[string]any{"component_name": headerComponent, "name": "Winter"}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTemplateFixture(t)

			w := f.do(t, "POST", "/admin/frontend-templates/design/create", f.admin, tt.body)

			expectStatus(t, w, tt.wantStatus)
			if tt.wantStatus != http.StatusOK {
				if n := f.count(t, "SELECT COUNT(*) FROM custom_template_designs"); n != 0 {
					t.Errorf("a rejected create must not add a template, found %d", n)
				}
				return
			}
			var resp struct {
				DesignID      int `json:"design_id"`
				ID            int `json:"id"`
				VersionNumber int `json:"version_number"`
			}
			decodeJSON(t, w.Body.Bytes(), &resp)
			var name, note, path string
			var number, designID int
			var active bool
			if err := f.db.QueryRow(`SELECT d.name, v.name, d.template_file_name, v.version_number, v.design_id, v.is_active
				FROM custom_templates v JOIN custom_template_designs d ON d.id = v.design_id WHERE v.id = ?`, resp.ID).
				Scan(&name, &note, &path, &number, &designID, &active); err != nil {
				t.Fatalf("loading created version: %v", err)
			}
			if name != "Winter" || path != headerTemplate || number != 1 || resp.VersionNumber != 1 || designID != resp.DesignID || active {
				t.Errorf("got name %q path %q number %d/%d design %d (resp %d) active %v", name, path, number, resp.VersionNumber, designID, resp.DesignID, active)
			}
			if want, _ := tt.body["note"].(string); note != want {
				t.Errorf("note = %q, want %q", note, want)
			}
			if got := f.templateText(t, resp.ID); got != Services.SanitizeTemplate(content) {
				t.Errorf("text = %q, want the sanitized %q", got, Services.SanitizeTemplate(content))
			}
		})
	}
}

func TestSaveFrontendTemplateVersion(t *testing.T) {
	const latestText = "<div>v2</div>"
	tests := []struct {
		name        string
		body        func(designID int) map[string]any
		wantStatus  int
		wantCreated bool
		wantNumber  int // version number of the returned id
	}{
		{"new text adds the next version", func(id int) map[string]any {
			return map[string]any{"design_id": id, "note": "menu fix", "content": "<div>v3</div>"}
		}, http.StatusOK, true, 3},
		{"same text and note adds nothing", func(id int) map[string]any {
			return map[string]any{"design_id": id, "note": "v2 note", "content": latestText}
		}, http.StatusOK, false, 2},
		{"same text with a new note adds a version", func(id int) map[string]any {
			return map[string]any{"design_id": id, "note": "other note", "content": latestText}
		}, http.StatusOK, true, 3},
		{"unknown template", func(int) map[string]any {
			return map[string]any{"design_id": 999999, "content": "<div>x</div>"}
		}, http.StatusNotFound, false, 0},
		{"missing content", func(id int) map[string]any {
			return map[string]any{"design_id": id}
		}, http.StatusBadRequest, false, 0},
		{"note too long", func(id int) map[string]any {
			return map[string]any{"design_id": id, "note": strings.Repeat("n", 256), "content": "<div>x</div>"}
		}, http.StatusBadRequest, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTemplateFixture(t)
			designID, live := f.addDesignVersion(t, headerTemplate, "Winter", "<div>v1</div>", true)
			latest := f.addVersion(t, headerTemplate, designID, 2, "v2 note", latestText, false)
			before := f.count(t, "SELECT COUNT(*) FROM custom_templates")

			w := f.do(t, "POST", "/admin/frontend-templates/component/save", f.admin, tt.body(designID))

			expectStatus(t, w, tt.wantStatus)
			after := f.count(t, "SELECT COUNT(*) FROM custom_templates")
			if created := after == before+1; created != tt.wantCreated {
				t.Errorf("new row = %v (rows %d -> %d), want %v", created, before, after, tt.wantCreated)
			}
			if f.templateText(t, live) != "<div>v1</div>" || f.templateText(t, latest) != latestText {
				t.Errorf("saving must never change existing versions")
			}
			if got := f.activeTemplateIDs(t, headerTemplate); len(got) != 1 || got[0] != live {
				t.Errorf("saving must not change what is published, active = %v", got)
			}
			if tt.wantStatus != http.StatusOK {
				return
			}
			var resp struct {
				ID            int  `json:"id"`
				VersionNumber int  `json:"version_number"`
				Created       bool `json:"created"`
			}
			decodeJSON(t, w.Body.Bytes(), &resp)
			if resp.Created != tt.wantCreated {
				t.Errorf("created = %v, want %v", resp.Created, tt.wantCreated)
			}
			if !tt.wantCreated && resp.ID != latest {
				t.Errorf("an unchanged save must return the latest version %d, got %d", latest, resp.ID)
			}
			if resp.VersionNumber != tt.wantNumber {
				t.Errorf("response version number = %d, want %d", resp.VersionNumber, tt.wantNumber)
			}
			if n := f.count(t, "SELECT version_number FROM custom_templates WHERE id = ? AND design_id = ?", resp.ID, designID); n != tt.wantNumber {
				t.Errorf("version number = %d, want %d", n, tt.wantNumber)
			}
		})
	}
}

func TestFrontendTemplateDesigns_List(t *testing.T) {
	f := newTemplateFixture(t)
	winter, _ := f.addDesignVersion(t, headerTemplate, "Winter", "<div>w1</div>", false)
	f.addVersion(t, headerTemplate, winter, 2, "", "<div>w2</div>", true)
	summer, _ := f.addDesignVersion(t, headerTemplate, "Summer", "<div>s1</div>", false)
	legacy := f.insert(t, "INSERT INTO custom_template_designs (template_file_name, name) VALUES (?, 'Legacy')", headerTemplate)
	f.insert(t, "INSERT INTO custom_templates (name, template_file_name, template_text, design_id, version_number) VALUES ('', ?, 'x', ?, 1)", headerTemplate, legacy)
	f.addDesignVersion(t, categoryTemplate, "Category design", "<div>c</div>", false)

	w := f.do(t, "GET", designsPath(headerComponent, 1), f.admin, nil)

	expectStatus(t, w, http.StatusOK)
	var resp designListResponse
	decodeJSON(t, w.Body.Bytes(), &resp)
	if resp.HasMore || !resp.HasPublished {
		t.Errorf("expected a single page with a published template, got has_more %v has_published %v", resp.HasMore, resp.HasPublished)
	}
	if len(resp.Designs) != 3 {
		t.Fatalf("expected the 3 header templates only, got %+v", resp.Designs)
	}
	// Most recently saved first.
	if resp.Designs[0].ID != legacy || resp.Designs[1].ID != summer || resp.Designs[2].ID != winter {
		t.Errorf("unexpected order %+v", resp.Designs)
	}
	w0 := resp.Designs[2]
	if w0.Name != "Winter" || w0.VersionCount != 2 || w0.PublishedVersion != 2 || w0.LastSaved == "" {
		t.Errorf("winter = %+v, want 2 versions, v2 published, a save date", w0)
	}
	if s := resp.Designs[1]; s.PublishedVersion != 0 || s.VersionCount != 1 {
		t.Errorf("summer = %+v, want 1 unpublished version", s)
	}
	if l := resp.Designs[0]; l.LastSaved != "" {
		t.Errorf("a template with only pre-versioning saves has no save date, got %q", l.LastSaved)
	}

	var category designListResponse
	cw := f.do(t, "GET", designsPath(categoryComponent, 1), f.admin, nil)
	expectStatus(t, cw, http.StatusOK)
	decodeJSON(t, cw.Body.Bytes(), &category)
	if category.HasPublished || len(category.Designs) != 1 {
		t.Errorf("category = %+v, want one unpublished template", category)
	}

	expectStatus(t, f.do(t, "GET", designsPath("src/app/components/nope", 1), f.admin, nil), http.StatusNotFound)
}

func TestFrontendTemplateLists_Paginate(t *testing.T) {
	f := newTemplateFixture(t)
	const total = 51
	designID, _ := f.addDesignVersion(t, headerTemplate, "Many versions", "<div>1</div>", false)
	for n := 2; n <= total; n++ {
		f.addVersion(t, headerTemplate, designID, n, "", fmt.Sprintf("<div>%d</div>", n), false)
	}
	for n := 2; n <= total; n++ {
		f.addDesignVersion(t, headerTemplate, fmt.Sprintf("Design %d", n), "<div>d</div>", false)
	}

	tests := []struct {
		name     string
		path     string
		count    func(body []byte) (int, bool)
		wantLen  int
		wantMore bool
	}{
		{"versions page 1", designVersionsPath(designID, 1), versionsPage, 50, true},
		{"versions page 2", designVersionsPath(designID, 2), versionsPage, 1, false},
		{"templates page 1", designsPath(headerComponent, 1), designsPage, 50, true},
		{"templates page 2", designsPath(headerComponent, 2), designsPage, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", tt.path, f.admin, nil)
			expectStatus(t, w, http.StatusOK)
			if n, more := tt.count(w.Body.Bytes()); n != tt.wantLen || more != tt.wantMore {
				t.Errorf("got %d items, has_more %v; want %d, %v", n, more, tt.wantLen, tt.wantMore)
			}
		})
	}
}

func versionsPage(body []byte) (int, bool) {
	var resp designVersionsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return -1, false
	}
	return len(resp.Versions), resp.HasMore
}

func designsPage(body []byte) (int, bool) {
	var resp designListResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return -1, false
	}
	return len(resp.Designs), resp.HasMore
}

func TestFrontendTemplateDesignVersions(t *testing.T) {
	f := newTemplateFixture(t)
	designID, v1 := f.addDesignVersion(t, headerTemplate, "Winter", "<div>1</div>", true)
	v2 := f.addVersion(t, headerTemplate, designID, 2, "menu fix", "<div>2</div>", false)

	w := f.do(t, "GET", designVersionsPath(designID, 1), f.admin, nil)

	expectStatus(t, w, http.StatusOK)
	var resp designVersionsResponse
	decodeJSON(t, w.Body.Bytes(), &resp)
	if resp.ID != designID || resp.Name != "Winter" || resp.ComponentName != headerComponent {
		t.Errorf("template = %d %q %q", resp.ID, resp.Name, resp.ComponentName)
	}
	if len(resp.Versions) != 2 {
		t.Fatalf("expected 2 versions, got %+v", resp.Versions)
	}
	newest, oldest := resp.Versions[0], resp.Versions[1]
	if newest.ID != v2 || newest.VersionNumber != 2 || newest.Note != "menu fix" || newest.IsActive || newest.SavedAt == "" {
		t.Errorf("newest = %+v", newest)
	}
	if oldest.ID != v1 || oldest.VersionNumber != 1 || !oldest.IsActive {
		t.Errorf("oldest = %+v", oldest)
	}

	expectStatus(t, f.do(t, "GET", designVersionsPath(999999, 1), f.admin, nil), http.StatusNotFound)
	expectStatus(t, f.do(t, "GET", "/admin/frontend-templates/design/abc/versions", f.admin, nil), http.StatusBadRequest)
}

func TestGetFrontendComponentVersion(t *testing.T) {
	f := newTemplateFixture(t)
	designID, _ := f.addDesignVersion(t, headerTemplate, "Winter", "<div>1</div>", false)
	v2 := f.addVersion(t, headerTemplate, designID, 2, "menu fix", "<div>2</div>", true)
	legacy := f.addTemplateVersion(t, headerTemplate, "ungrouped", "<div>old</div>", false)

	w := f.do(t, "GET", fmt.Sprintf("/admin/frontend-templates/component/version/%d", v2), f.admin, nil)

	expectStatus(t, w, http.StatusOK)
	var resp struct {
		ID            int    `json:"id"`
		VersionNumber int    `json:"version_number"`
		Note          string `json:"note"`
		IsActive      bool   `json:"is_active"`
		TemplateText  string `json:"template_text"`
		DesignID      int    `json:"design_id"`
		DesignName    string `json:"design_name"`
		ComponentName string `json:"component_name"`
	}
	decodeJSON(t, w.Body.Bytes(), &resp)
	if resp.ID != v2 || resp.VersionNumber != 2 || resp.Note != "menu fix" || !resp.IsActive || resp.TemplateText != "<div>2</div>" ||
		resp.DesignID != designID || resp.DesignName != "Winter" || resp.ComponentName != headerComponent {
		t.Errorf("unexpected version %+v", resp)
	}

	expectStatus(t, f.do(t, "GET", "/admin/frontend-templates/component/version/999999", f.admin, nil), http.StatusNotFound)
	expectStatus(t, f.do(t, "GET", fmt.Sprintf("/admin/frontend-templates/component/version/%d", legacy), f.admin, nil), http.StatusNotFound)
}

func TestRenameFrontendTemplateDesign(t *testing.T) {
	tests := []struct {
		name       string
		id         func(designID int) int
		newName    string
		wantStatus int
		wantName   string
	}{
		{"renames", func(id int) int { return id }, "  Spring  ", http.StatusOK, "Spring"},
		{"same name is fine", func(id int) int { return id }, "Winter", http.StatusOK, "Winter"},
		{"blank name", func(id int) int { return id }, "  ", http.StatusBadRequest, "Winter"},
		{"unknown template", func(int) int { return 999999 }, "Spring", http.StatusNotFound, "Winter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTemplateFixture(t)
			designID, _ := f.addDesignVersion(t, headerTemplate, "Winter", "<div>1</div>", false)

			w := f.do(t, "POST", fmt.Sprintf("/admin/frontend-templates/design/%d/rename", tt.id(designID)), f.admin,
				map[string]any{"name": tt.newName})

			expectStatus(t, w, tt.wantStatus)
			var name string
			if err := f.db.QueryRow("SELECT name FROM custom_template_designs WHERE id = ?", designID).Scan(&name); err != nil {
				t.Fatalf("loading template: %v", err)
			}
			if name != tt.wantName {
				t.Errorf("name = %q, want %q", name, tt.wantName)
			}
		})
	}
}

func TestPublishFrontendTemplate_ReplacesLiveVersionOfAnotherTemplate(t *testing.T) {
	f := newTemplateFixture(t)
	_, winterLive := f.addDesignVersion(t, headerTemplate, "Winter", "<div>winter</div>", true)
	_, summer := f.addDesignVersion(t, headerTemplate, "Summer", "<div>summer</div>", false)

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/frontend-templates/component/%d/publish", summer), f.admin, nil), http.StatusOK)

	if got := f.activeTemplateIDs(t, headerTemplate); len(got) != 1 || got[0] != summer {
		t.Errorf("expected only the summer version %d live (winter was %d), got %v", summer, winterLive, got)
	}
	if got := runtimeTemplates(t, f.getRuntimeScript(t, nil).Body.String())["header"]; got != "<div>summer</div>" {
		t.Errorf("runtime header = %q, want the summer template", got)
	}
}

func TestInitCustomTemplateDesigns_GroupsLegacyVersionsByName(t *testing.T) {
	f := newTemplateFixture(t)
	winter1 := f.addTemplateVersion(t, headerTemplate, "Winter", "<div>w1</div>", false)
	summer1 := f.addTemplateVersion(t, headerTemplate, "Summer", "<div>s1</div>", false)
	winter2 := f.addTemplateVersion(t, headerTemplate, "Winter", "<div>w2</div>", true)
	category := f.addTemplateVersion(t, categoryTemplate, "Winter", "<div>c</div>", false)
	grouped, groupedVersion := f.addDesignVersion(t, headerTemplate, "Winter", "<div>already grouped</div>", false)

	if err := Services.InitCustomTemplateDesigns(f.db); err != nil {
		t.Fatalf("InitCustomTemplateDesigns: %v", err)
	}

	type placement struct {
		designName, path, note string
		number                 int
		designID               int
	}
	load := func(id int) placement {
		var p placement
		if err := f.db.QueryRow(`SELECT d.name, d.template_file_name, v.name, v.version_number, d.id
			FROM custom_templates v JOIN custom_template_designs d ON d.id = v.design_id WHERE v.id = ?`, id).
			Scan(&p.designName, &p.path, &p.note, &p.number, &p.designID); err != nil {
			t.Fatalf("loading version %d: %v", id, err)
		}
		return p
	}
	w1, w2, s1, c, g := load(winter1), load(winter2), load(summer1), load(category), load(groupedVersion)
	if w1.designID != w2.designID || w1.designName != "Winter" || w1.number != 1 || w2.number != 2 || w1.note != "" {
		t.Errorf("winter versions = %+v, %+v; want one Winter template numbered 1, 2 with the name moved off the versions", w1, w2)
	}
	if s1.designID == w1.designID || s1.designName != "Summer" || s1.number != 1 {
		t.Errorf("summer = %+v, want its own template", s1)
	}
	if c.designID == w1.designID || c.path != categoryTemplate || c.number != 1 {
		t.Errorf("category = %+v, want a template of its own component", c)
	}
	if g.designID != grouped || g.number != 1 || g.note != "" {
		t.Errorf("an already grouped version must stay as it was, got %+v", g)
	}
	if got := f.activeTemplateIDs(t, headerTemplate); len(got) != 1 || got[0] != winter2 {
		t.Errorf("grouping must keep the published version, active = %v", got)
	}

	designs := f.count(t, "SELECT COUNT(*) FROM custom_template_designs")
	if err := Services.InitCustomTemplateDesigns(f.db); err != nil {
		t.Fatalf("second InitCustomTemplateDesigns: %v", err)
	}
	if again := f.count(t, "SELECT COUNT(*) FROM custom_template_designs"); again != designs {
		t.Errorf("a second run must change nothing, templates %d -> %d", designs, again)
	}
}

// Forums imported from a self-hosted server keep their tables' collation while tables added
// later take the database default, so the two tables the grouping joins can differ.
func TestInitCustomTemplateDesigns_MixedCollations(t *testing.T) {
	tests := []struct {
		name, templatesCollation, designsCollation string
	}{
		{"same collation", "utf8mb4_unicode_ci", "utf8mb4_unicode_ci"},
		{"imported templates, new designs table", "utf8mb4_general_ci", "utf8mb4_unicode_ci"},
		{"new templates table, imported designs", "utf8mb4_unicode_ci", "utf8mb4_general_ci"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTemplateFixture(t)
			for table, collation := range map[string]string{"custom_templates": tt.templatesCollation, "custom_template_designs": tt.designsCollation} {
				if _, err := f.db.Exec("ALTER TABLE " + table + " CONVERT TO CHARACTER SET utf8mb4 COLLATE " + collation); err != nil {
					t.Fatalf("converting %s: %v", table, err)
				}
			}
			version := f.addTemplateVersion(t, headerTemplate, "Winter", "<div>w</div>", true)

			if err := Services.InitCustomTemplateDesigns(f.db); err != nil {
				t.Fatalf("InitCustomTemplateDesigns: %v", err)
			}
			var designName string
			if err := f.db.QueryRow(`SELECT d.name FROM custom_templates v JOIN custom_template_designs d ON d.id = v.design_id WHERE v.id = ?`, version).Scan(&designName); err != nil {
				t.Fatalf("version %d was not grouped: %v", version, err)
			}
			if designName != "Winter" {
				t.Errorf("design name = %q, want Winter", designName)
			}
		})
	}
}
