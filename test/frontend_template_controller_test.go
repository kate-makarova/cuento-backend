package test

import (
	"bytes"
	"compress/gzip"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	headerComponent   = "src/app/components/header"
	headerTemplate    = "src/app/components/header/header.custom.component.html"
	categoryComponent = "src/app/components/category"
	categoryTemplate  = "src/app/components/category/category.custom.component.html"
	runtimeScriptPath = "/frontend-templates/runtime.js"
	emptyRuntimeBody  = "window.__cuentoRuntimeTemplates={};\n"
)

// newTemplateFixture resets the database and the runtime script cache, which outlives a single test.
func newTemplateFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	Services.InvalidateRuntimeTemplatesScript(f.db)
	return f
}

func (f *fixture) addTemplateVersion(t *testing.T, templatePath, name, text string, active bool) int {
	t.Helper()
	return f.insert(t, "INSERT INTO custom_templates (name, template_file_name, template_text, is_active) VALUES (?, ?, ?, ?)",
		name, templatePath, text, active)
}

func (f *fixture) templateText(t *testing.T, id int) string {
	t.Helper()
	var text string
	if err := f.db.QueryRow("SELECT template_text FROM custom_templates WHERE id = ?", id).Scan(&text); err != nil {
		t.Fatalf("loading template %d: %v", id, err)
	}
	return text
}

func (f *fixture) activeTemplateIDs(t *testing.T, templatePath string) []int {
	t.Helper()
	rows, err := f.db.Query("SELECT id FROM custom_templates WHERE template_file_name = ? AND is_active = 1 ORDER BY id", templatePath)
	if err != nil {
		t.Fatalf("loading active templates: %v", err)
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scanning active template: %v", err)
		}
		ids = append(ids, id)
	}
	return ids
}

// getRuntimeScript requests the script as a guest with the given request headers.
func (f *fixture) getRuntimeScript(t *testing.T, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", runtimeScriptPath, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	newTestRouter(f.db).ServeHTTP(w, req)
	return w
}

// runtimeTemplates decodes the templates object out of the script body.
func runtimeTemplates(t *testing.T, body string) map[string]string {
	t.Helper()
	const prefix = "window.__cuentoRuntimeTemplates="
	if !strings.HasPrefix(body, prefix) || !strings.HasSuffix(body, ";\n") {
		t.Fatalf("unexpected script body: %q", body)
	}
	var templates map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(body, prefix), ";\n")), &templates); err != nil {
		t.Fatalf("decoding templates from %q: %v", body, err)
	}
	return templates
}

func TestFrontendTemplateAdminEndpoints_Access(t *testing.T) {
	type endpoint struct {
		method, path string
		body         func(versionID int) any
		success      int
	}
	endpoints := []endpoint{
		{"GET", "/admin/frontend-templates/components", nil, http.StatusOK},
		{"GET", "/admin/frontend-templates/components-versions/" + headerComponent, nil, http.StatusOK},
		{"GET", "/admin/frontend-templates/component/version/%d", nil, http.StatusOK},
		{"POST", "/admin/frontend-templates/component/save", func(int) any {
			return map[string]any{"component_name": headerComponent, "name": "v", "content": "<div>x</div>"}
		}, http.StatusOK},
		{"POST", "/admin/frontend-templates/component/%d/publish", nil, http.StatusOK},
		{"POST", "/admin/frontend-templates/component/unpublish/" + headerComponent, nil, http.StatusOK},
	}
	callers := []struct {
		name   string
		caller func(f *fixture) int
		want   func(e endpoint) int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, func(endpoint) int { return http.StatusUnauthorized }},
		{"user role", func(f *fixture) int { return f.member }, func(endpoint) int { return http.StatusForbidden }},
		{"guest role", func(f *fixture) int { return f.guestUser }, func(endpoint) int { return http.StatusForbidden }},
		{"admin", func(f *fixture) int { return f.admin }, func(e endpoint) int { return e.success }},
	}
	for _, e := range endpoints {
		for _, c := range callers {
			t.Run(e.method+" "+e.path+"/"+c.name, func(t *testing.T) {
				f := newTemplateFixture(t)
				versionID := f.addTemplateVersion(t, headerTemplate, "v1", "<div>v1</div>", false)
				path := e.path
				if strings.Contains(path, "%d") {
					path = fmt.Sprintf(path, versionID)
				}
				var body any
				if e.body != nil {
					body = e.body(versionID)
				}
				expectStatus(t, f.do(t, e.method, path, c.caller(f), body), c.want(e))
			})
		}
	}
}

func TestRuntimeTemplatesScript_ServesOnlyPublishedByKey(t *testing.T) {
	f := newTemplateFixture(t)
	f.addTemplateVersion(t, headerTemplate, "old", "<div>old header</div>", false)
	f.addTemplateVersion(t, headerTemplate, "live", "<div>live header</div>", true)
	f.addTemplateVersion(t, categoryTemplate, "draft", "<div>draft category</div>", false)
	f.addTemplateVersion(t, "src/app/components/removed/removed.custom.component.html", "stale", "<div>gone</div>", true)

	w := f.getRuntimeScript(t, nil)

	expectStatus(t, w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("expected a JavaScript content type, got %q", ct)
	}
	got := runtimeTemplates(t, w.Body.String())
	want := map[string]string{"header": "<div>live header</div>"}
	if len(got) != len(want) || got["header"] != want["header"] {
		t.Errorf("expected templates %v, got %v", want, got)
	}
}

func TestRuntimeTemplatesScript_EmptyWhenNothingPublished(t *testing.T) {
	f := newTemplateFixture(t)
	f.addTemplateVersion(t, headerTemplate, "draft", "<div>draft</div>", false)

	w := f.getRuntimeScript(t, nil)

	expectStatus(t, w, http.StatusOK)
	if w.Body.String() != emptyRuntimeBody {
		t.Errorf("expected %q, got %q", emptyRuntimeBody, w.Body.String())
	}
}

func TestRuntimeTemplatesScript_EscapesScriptBreakout(t *testing.T) {
	f := newTemplateFixture(t)
	f.addTemplateVersion(t, headerTemplate, "live", "</script><script>alert(1)</script>", true)

	body := f.getRuntimeScript(t, nil).Body.String()

	if strings.Contains(body, "</script>") {
		t.Errorf("script body must not contain a raw </script>: %q", body)
	}
	if got := runtimeTemplates(t, body)["header"]; got != "</script><script>alert(1)</script>" {
		t.Errorf("template text did not round-trip, got %q", got)
	}
}

func TestRuntimeTemplatesScript_CachingHeaders(t *testing.T) {
	tests := []struct {
		name        string
		headers     func(etag string) map[string]string
		wantStatus  int
		wantGzip    bool
		wantEmptyRs bool
	}{
		{"plain", func(string) map[string]string { return nil }, http.StatusOK, false, false},
		{"gzip accepted", func(string) map[string]string { return map[string]string{"Accept-Encoding": "gzip, br"} }, http.StatusOK, true, false},
		{"matching etag", func(etag string) map[string]string { return map[string]string{"If-None-Match": etag} }, http.StatusNotModified, false, true},
		{"stale etag", func(string) map[string]string { return map[string]string{"If-None-Match": `"stale"`} }, http.StatusOK, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTemplateFixture(t)
			f.addTemplateVersion(t, headerTemplate, "live", "<div>live header</div>", true)
			first := f.getRuntimeScript(t, nil)
			etag := first.Header().Get("ETag")
			if etag == "" {
				t.Fatalf("expected an ETag header")
			}

			w := f.getRuntimeScript(t, tt.headers(etag))

			expectStatus(t, w, tt.wantStatus)
			if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=60, stale-while-revalidate=86400" {
				t.Errorf("unexpected Cache-Control %q", cc)
			}
			if w.Header().Get("ETag") != etag {
				t.Errorf("expected ETag %s, got %s", etag, w.Header().Get("ETag"))
			}
			if tt.wantEmptyRs && w.Body.Len() != 0 {
				t.Errorf("expected empty body on 304, got %q", w.Body.String())
			}
			if gotGzip := w.Header().Get("Content-Encoding") == "gzip"; gotGzip != tt.wantGzip {
				t.Fatalf("gzip = %v, want %v", gotGzip, tt.wantGzip)
			}
			if tt.wantGzip {
				r, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
				if err != nil {
					t.Fatalf("opening gzip body: %v", err)
				}
				plain, err := io.ReadAll(r)
				if err != nil {
					t.Fatalf("reading gzip body: %v", err)
				}
				if string(plain) != first.Body.String() {
					t.Errorf("gzip body decodes to %q, want %q", plain, first.Body.String())
				}
			}
		})
	}
}

func TestRuntimeTemplatesScript_FollowsPublishAndUnpublish(t *testing.T) {
	f := newTemplateFixture(t)
	versionID := f.addTemplateVersion(t, headerTemplate, "v1", "<div>v1</div>", false)

	before := f.getRuntimeScript(t, nil) // warms the cache with no templates
	if before.Body.String() != emptyRuntimeBody {
		t.Fatalf("expected no templates before publish, got %q", before.Body.String())
	}

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/frontend-templates/component/%d/publish", versionID), f.admin, nil), http.StatusOK)
	published := f.getRuntimeScript(t, nil)
	if got := runtimeTemplates(t, published.Body.String())["header"]; got != "<div>v1</div>" {
		t.Errorf("expected the published header after publish, got %q", got)
	}
	if published.Header().Get("ETag") == before.Header().Get("ETag") {
		t.Errorf("ETag must change when the published templates change")
	}

	expectStatus(t, f.do(t, "POST", "/admin/frontend-templates/component/unpublish/"+headerComponent, f.admin, nil), http.StatusOK)
	if body := f.getRuntimeScript(t, nil).Body.String(); body != emptyRuntimeBody {
		t.Errorf("expected no templates after unpublish, got %q", body)
	}
}

func TestPublishFrontendTemplate_ActivatesOnlyChosenVersion(t *testing.T) {
	f := newTemplateFixture(t)
	v1 := f.addTemplateVersion(t, headerTemplate, "v1", "<div>v1</div>", true)
	v2 := f.addTemplateVersion(t, headerTemplate, "v2", "<div>v2</div>", false)
	otherLive := f.addTemplateVersion(t, categoryTemplate, "category", "<div>c</div>", true)

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/frontend-templates/component/%d/publish", v2), f.admin, nil), http.StatusOK)

	if got := f.activeTemplateIDs(t, headerTemplate); len(got) != 1 || got[0] != v2 {
		t.Errorf("expected only version %d active for the header (v1 was %d), got %v", v2, v1, got)
	}
	if got := f.activeTemplateIDs(t, categoryTemplate); len(got) != 1 || got[0] != otherLive {
		t.Errorf("publishing the header must not touch other components, category active = %v", got)
	}
}

func TestPublishFrontendTemplate_InvalidVersion(t *testing.T) {
	tests := []struct {
		name string
		path string
		want int
	}{
		{"unknown id", "/admin/frontend-templates/component/999999/publish", http.StatusNotFound},
		{"non-numeric id", "/admin/frontend-templates/component/abc/publish", http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTemplateFixture(t)
			expectStatus(t, f.do(t, "POST", tt.path, f.admin, nil), tt.want)
		})
	}
}

func TestUnpublishFrontendTemplate_Idempotent(t *testing.T) {
	f := newTemplateFixture(t)
	f.addTemplateVersion(t, headerTemplate, "live", "<div>live</div>", true)
	path := "/admin/frontend-templates/component/unpublish/" + headerComponent

	expectStatus(t, f.do(t, "POST", path, f.admin, nil), http.StatusOK)
	expectStatus(t, f.do(t, "POST", path, f.admin, nil), http.StatusOK)

	if got := f.activeTemplateIDs(t, headerTemplate); len(got) != 0 {
		t.Errorf("expected no active header versions, got %v", got)
	}
}

func TestUnpublishFrontendTemplate_UnknownComponent(t *testing.T) {
	f := newTemplateFixture(t)
	expectStatus(t, f.do(t, "POST", "/admin/frontend-templates/component/unpublish/src/app/components/nope", f.admin, nil), http.StatusNotFound)
}

func TestSaveFrontendTemplate(t *testing.T) {
	const newText = "<div class=\"new\">new</div>"
	tests := []struct {
		name string
		// setup returns the id to send (nil for none) and the id of a version that must stay untouched (0 for none).
		setup      func(f *fixture) (sendID *int, untouched int)
		component  string
		wantStatus int
		wantNewRow bool
	}{
		{"new version", func(f *fixture) (*int, int) { return nil, 0 }, headerComponent, http.StatusOK, true},
		{"update draft in place", func(f *fixture) (*int, int) {
			id := f.addTemplateVersion(t, headerTemplate, "draft", "<div>old</div>", false)
			return &id, 0
		}, headerComponent, http.StatusOK, false},
		{"saving over the live version creates a new one", func(f *fixture) (*int, int) {
			id := f.addTemplateVersion(t, headerTemplate, "live", "<div>live</div>", true)
			return &id, id
		}, headerComponent, http.StatusOK, true},
		{"version of another component", func(f *fixture) (*int, int) {
			id := f.addTemplateVersion(t, categoryTemplate, "category", "<div>c</div>", false)
			return &id, id
		}, headerComponent, http.StatusNotFound, false},
		{"unknown component", func(f *fixture) (*int, int) { return nil, 0 }, "src/app/components/nope", http.StatusNotFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTemplateFixture(t)
			sendID, untouched := tt.setup(f)
			var untouchedText string
			if untouched != 0 {
				untouchedText = f.templateText(t, untouched)
			}
			before := f.count(t, "SELECT COUNT(*) FROM custom_templates")

			body := map[string]any{"component_name": tt.component, "name": "saved", "content": newText}
			if sendID != nil {
				body["id"] = *sendID
			}
			w := f.do(t, "POST", "/admin/frontend-templates/component/save", f.admin, body)

			expectStatus(t, w, tt.wantStatus)
			after := f.count(t, "SELECT COUNT(*) FROM custom_templates")
			if gotNewRow := after == before+1; gotNewRow != tt.wantNewRow {
				t.Errorf("new row = %v (rows %d -> %d), want %v", gotNewRow, before, after, tt.wantNewRow)
			}
			if untouched != 0 && f.templateText(t, untouched) != untouchedText {
				t.Errorf("version %d must not change, text is now %q", untouched, f.templateText(t, untouched))
			}
			if tt.wantStatus != http.StatusOK {
				return
			}
			var resp struct {
				ID int `json:"id"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decoding response: %v", err)
			}
			if sendID != nil && !tt.wantNewRow && resp.ID != *sendID {
				t.Errorf("expected the draft id %d back, got %d", *sendID, resp.ID)
			}
			if got := f.templateText(t, resp.ID); got != Services.SanitizeTemplate(newText) {
				t.Errorf("saved text = %q, want %q", got, Services.SanitizeTemplate(newText))
			}
			if n := f.count(t, "SELECT COUNT(*) FROM custom_templates WHERE id = ? AND is_active = 1", resp.ID); n != 0 {
				t.Errorf("a saved version must not be live")
			}
		})
	}
}

func TestGetFrontendComponents_ActiveFromDatabase(t *testing.T) {
	f := newTemplateFixture(t)
	f.addTemplateVersion(t, headerTemplate, "live", "<div>live</div>", true)
	f.addTemplateVersion(t, categoryTemplate, "draft", "<div>draft</div>", false)

	w := f.do(t, "GET", "/admin/frontend-templates/components", f.admin, nil)

	expectStatus(t, w, http.StatusOK)
	var comps []struct {
		Name   string `json:"name"`
		Active bool   `json:"active"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &comps); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(comps) != len(Services.FrontendComponents) {
		t.Fatalf("expected %d components, got %d", len(Services.FrontendComponents), len(comps))
	}
	for _, c := range comps {
		if want := c.Name == headerComponent; c.Active != want {
			t.Errorf("component %s active = %v, want %v", c.Name, c.Active, want)
		}
	}
}

// The frontend finds a component's default template at /template-defaults/<key>/<key>.component.html
// and its runtime override by key, so every key must be its component's directory name.
func TestFrontendComponents_KeyMatchesDirectory(t *testing.T) {
	t.Parallel()
	for _, comp := range Services.FrontendComponents {
		dir := comp.Name[strings.LastIndex(comp.Name, "/")+1:]
		if comp.Key != dir {
			t.Errorf("component %s: key %q must equal its directory %q", comp.Name, comp.Key, dir)
		}
		if want := comp.Name + "/" + dir + ".component.html"; comp.DefaultPath != want {
			t.Errorf("component %s: default path %q, want %q", comp.Name, comp.DefaultPath, want)
		}
	}
}

func TestHeaderLinksTemplates_ListedSavedAndPublished(t *testing.T) {
	cases := []struct {
		name              string
		key               string
		descriptionPrefix string
		text              string
		marker            string
	}{
		{name: "navlinks", key: "navlinks", descriptionPrefix: "The main navigation menu",
			text: `<ul class="custom-nav"><li><a routerLink="/">Start</a></li></ul>`, marker: `class="custom-nav"`},
		{name: "ulinks", key: "ulinks", descriptionPrefix: "The secondary navigation menu",
			text: `<ul class="custom-ulinks"><li><a routerLink="/user-list">People</a></li></ul>`, marker: `class="custom-ulinks"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			component := "src/app/components/" + tc.key
			f := newTemplateFixture(t)

			list := f.do(t, "GET", "/admin/frontend-templates/components", f.admin, nil)
			expectStatus(t, list, http.StatusOK)
			var components []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			}
			if err := json.Unmarshal(list.Body.Bytes(), &components); err != nil {
				t.Fatalf("decoding components: %v", err)
			}
			found := false
			for _, c := range components {
				if c.Name == component {
					found = true
					if !strings.HasPrefix(c.Description, tc.descriptionPrefix) {
						t.Errorf("expected the localized %s description, got %q", tc.key, c.Description)
					}
				}
			}
			if !found {
				t.Fatalf("%s missing from the component list: %s", tc.key, list.Body.String())
			}

			saved := f.do(t, "POST", "/admin/frontend-templates/component/save", f.admin,
				map[string]any{"component_name": component, "name": "custom " + tc.key, "content": tc.text})
			expectStatus(t, saved, http.StatusOK)
			var savedBody struct {
				ID int `json:"id"`
			}
			if err := json.Unmarshal(saved.Body.Bytes(), &savedBody); err != nil {
				t.Fatalf("decoding save response: %v", err)
			}

			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/frontend-templates/component/%d/publish", savedBody.ID), f.admin, nil), http.StatusOK)
			templates := runtimeTemplates(t, f.getRuntimeScript(t, nil).Body.String())
			if !strings.Contains(templates[tc.key], tc.marker) {
				t.Errorf("expected the published %s template under key %s, got %v", tc.key, tc.key, templates)
			}
			if len(templates) != 1 {
				t.Errorf("publishing %s must publish only that template, got %v", tc.key, templates)
			}
		})
	}
}
