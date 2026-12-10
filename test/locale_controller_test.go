package test

import (
	"bytes"
	"compress/gzip"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Default rows from default_tables.sql.
const (
	englishLocaleID = 1
	russianLocaleID = 2
)

const germanTS = `export const TRANSLATIONS_DE = {
  "admin.locales": "Sprachen",
  "common.cancel": "Abbrechen",
};
`
const germanJSON = `{"date.today": "Heute"}`

// newLocaleFixture resets the database and the site's locale caches, which outlive a single test.
func newLocaleFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	Services.InvalidateLocales(f.db)
	return f
}

// addLocale inserts a locale row with optional forum translations ("" = none).
func (f *fixture) addLocale(t *testing.T, code, fileBase string, installed bool, frontend, backend string) int {
	t.Helper()
	var fe, be any
	if frontend != "" {
		fe = frontend
	}
	if backend != "" {
		be = backend
	}
	return f.insert(t, `INSERT INTO locales (human_name, code, front_end_file_name, back_end_file_name, is_installed, frontend_translations, backend_translations)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, code, code, fileBase+".ts", fileBase+".json", installed, fe, be)
}

type formFile struct{ field, name, content string }

// doForm sends a multipart form through the test router. userID 0 sends no token.
func (f *fixture) doForm(t *testing.T, path string, userID int, fields map[string]string, files ...formFile) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("writing field %s: %v", k, err)
		}
	}
	for _, file := range files {
		w, err := mw.CreateFormFile(file.field, file.name)
		if err != nil {
			t.Fatalf("creating form file %s: %v", file.field, err)
		}
		if _, err := io.WriteString(w, file.content); err != nil {
			t.Fatalf("writing form file %s: %v", file.field, err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("closing form: %v", err)
	}
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if userID != 0 {
		req.Header.Set("Authorization", "Bearer "+signToken(t, userID))
	}
	w := httptest.NewRecorder()
	newTestRouter(f.db).ServeHTTP(w, req)
	return w
}

func (f *fixture) getAsGuest(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	newTestRouter(f.db).ServeHTTP(w, req)
	return w
}

type runtimeLocaleEntry struct {
	Code          string   `json:"code"`
	LangPrefixes  []string `json:"langPrefixes"`
	AngularLocale string   `json:"angularLocale"`
}

func (f *fixture) runtimeLocales(t *testing.T) []runtimeLocaleEntry {
	t.Helper()
	w := f.getAsGuest(t, "/locale/runtime.js", nil)
	expectStatus(t, w, http.StatusOK)
	const prefix = "window.__cuentoLocales="
	body := w.Body.String()
	if !strings.HasPrefix(body, prefix) {
		t.Fatalf("script does not start with %q: %q", prefix, body)
	}
	var locales []runtimeLocaleEntry
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(body, prefix), ";\n")), &locales); err != nil {
		t.Fatalf("decoding locales from %q: %v", body, err)
	}
	return locales
}

func (f *fixture) translations(t *testing.T, code string) map[string]string {
	t.Helper()
	w := f.getAsGuest(t, "/locale/translations/"+code, nil)
	expectStatus(t, w, http.StatusOK)
	var m map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("decoding translations: %v", err)
	}
	return m
}

func localeCodes(locales []runtimeLocaleEntry) []string {
	codes := []string{}
	for _, l := range locales {
		codes = append(codes, l.Code)
	}
	return codes
}

func TestLocaleAdminEndpoints_Access(t *testing.T) {
	type endpoint struct {
		name string
		send func(f *fixture, userID, germanID int) *httptest.ResponseRecorder
	}
	post := func(path string) func(f *fixture, userID, germanID int) *httptest.ResponseRecorder {
		return func(f *fixture, userID, germanID int) *httptest.ResponseRecorder {
			return f.do(t, "POST", fmt.Sprintf(path, germanID), userID, nil)
		}
	}
	get := func(path string) func(f *fixture, userID, germanID int) *httptest.ResponseRecorder {
		return func(f *fixture, userID, germanID int) *httptest.ResponseRecorder {
			return f.do(t, "GET", fmt.Sprintf(path, germanID), userID, nil)
		}
	}
	endpoints := []endpoint{
		{"download frontend", get("/admin/locale/%d/download/frontend")},
		{"download backend", get("/admin/locale/%d/download/backend")},
		{"upload", func(f *fixture, userID, _ int) *httptest.ResponseRecorder {
			return f.doForm(t, "/admin/locale/upload", userID, map[string]string{"human_name": "Français", "code": "fr-FR"},
				formFile{"frontend_file", "fr.ts", `export const T = {"a": "b"};`}, formFile{"backend_file", "fr.json", `{"a": "b"}`})
		}},
		{"reupload", func(f *fixture, userID, germanID int) *httptest.ResponseRecorder {
			return f.doForm(t, fmt.Sprintf("/admin/locale/%d/reupload", germanID), userID, nil, formFile{"frontend_file", "de.ts", germanTS})
		}},
		{"install", post("/admin/locale/%d/install")},
		{"uninstall", post("/admin/locale/%d/uninstall")},
		{"delete", post("/admin/locale/%d/delete")},
	}
	callers := []struct {
		name   string
		caller func(f *fixture) int
		want   int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"user role", func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"guest role", func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"admin", func(f *fixture) int { return f.admin }, http.StatusOK},
	}
	for _, e := range endpoints {
		for _, c := range callers {
			t.Run(e.name+"/"+c.name, func(t *testing.T) {
				f := newLocaleFixture(t)
				germanID := f.addLocale(t, "de-DE", "de", false, `{"a":"b"}`, germanJSON)
				expectStatus(t, e.send(f, c.caller(f), germanID), c.want)
			})
		}
	}
}

func TestLocalesScript_ListsInstalledLocalesExceptDefault(t *testing.T) {
	f := newLocaleFixture(t)
	f.addLocale(t, "de-DE", "de", false, `{"a":"b"}`, "")
	f.addLocale(t, "eo", "eo", true, `{"a":"b"}`, "")

	got := f.runtimeLocales(t)

	want := []runtimeLocaleEntry{
		{Code: "ru-RU", LangPrefixes: []string{"ru"}, AngularLocale: "ru"},
		{Code: "eo", LangPrefixes: []string{"eo"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("locales = %+v, want %+v", got, want)
	}
}

func TestLocalesScript_FollowsInstallAndUninstall(t *testing.T) {
	f := newLocaleFixture(t)
	germanID := f.addLocale(t, "de-DE", "de", false, `{"a":"b"}`, "")
	if codes := localeCodes(f.runtimeLocales(t)); !reflect.DeepEqual(codes, []string{"ru-RU"}) {
		t.Fatalf("before install: %v", codes)
	}

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/locale/%d/install", germanID), f.admin, nil), http.StatusOK)
	if codes := localeCodes(f.runtimeLocales(t)); !reflect.DeepEqual(codes, []string{"ru-RU", "de-DE"}) {
		t.Errorf("after install: %v", codes)
	}

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/locale/%d/uninstall", russianLocaleID), f.admin, nil), http.StatusOK)
	if codes := localeCodes(f.runtimeLocales(t)); !reflect.DeepEqual(codes, []string{"de-DE"}) {
		t.Errorf("after uninstalling ru: %v", codes)
	}
}

func TestLocalesScript_CachingHeaders(t *testing.T) {
	f := newLocaleFixture(t)
	first := f.getAsGuest(t, "/locale/runtime.js", map[string]string{"Accept-Encoding": "gzip"})
	expectStatus(t, first, http.StatusOK)
	if ct := first.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("content type = %q", ct)
	}
	zr, err := gzip.NewReader(first.Body)
	if err != nil {
		t.Fatalf("response is not gzip: %v", err)
	}
	plain, _ := io.ReadAll(zr)
	if !strings.HasPrefix(string(plain), "window.__cuentoLocales=") {
		t.Errorf("unzipped body = %q", plain)
	}

	etag := first.Header().Get("ETag")
	expectStatus(t, f.getAsGuest(t, "/locale/runtime.js", map[string]string{"If-None-Match": etag}), http.StatusNotModified)
}

func TestLocaleTranslations_ServesShippedStrings(t *testing.T) {
	f := newLocaleFixture(t)
	got := f.translations(t, "ru-RU")
	if got["postform.writeMessage"] != "Напишите ваше сообщение и нажмите «Отправить»" {
		t.Errorf("postform.writeMessage = %q", got["postform.writeMessage"])
	}
}

func TestLocaleTranslations_ForumStringsOverrideShipped(t *testing.T) {
	f := newLocaleFixture(t)
	f.exec(t, "UPDATE locales SET frontend_translations = ? WHERE id = ?", `{"postform.writeMessage": "Своё"}`, russianLocaleID)

	got := f.translations(t, "ru-RU")

	if got["postform.writeMessage"] != "Своё" {
		t.Errorf("overridden key = %q, want the forum's text", got["postform.writeMessage"])
	}
	if got["common.cancel"] == "" {
		t.Error("keys the forum did not override must still come from the shipped file")
	}
}

func TestLocaleTranslations_NotServed(t *testing.T) {
	tests := []struct{ name, code string }{
		{"default locale", "en-CA"},
		{"not installed", "de-DE"},
		{"unknown", "xx-YY"},
		{"not a language tag", "..%2Fen"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLocaleFixture(t)
			f.addLocale(t, "de-DE", "de", false, `{"a":"b"}`, "")
			expectStatus(t, f.getAsGuest(t, "/locale/translations/"+tt.code, nil), http.StatusNotFound)
		})
	}
}

func TestUploadLocale_StoresInDatabaseNotOnDisk(t *testing.T) {
	f := newLocaleFixture(t)
	before, err := os.ReadDir("../locales")
	if err != nil {
		t.Fatalf("listing locales dir: %v", err)
	}

	w := f.doForm(t, "/admin/locale/upload", f.admin, map[string]string{"human_name": "Deutsch", "code": "de-DE"},
		formFile{"frontend_file", "de.ts", germanTS}, formFile{"backend_file", "de.json", germanJSON})
	expectStatus(t, w, http.StatusOK)

	after, _ := os.ReadDir("../locales")
	if len(after) != len(before) {
		t.Errorf("upload wrote to the shared locales directory: %d files before, %d after", len(before), len(after))
	}
	var installed bool
	var fe, be string
	if err := f.db.QueryRow("SELECT is_installed, frontend_translations, backend_translations FROM locales WHERE code = 'de-DE'").Scan(&installed, &fe, &be); err != nil {
		t.Fatalf("loading uploaded locale: %v", err)
	}
	if installed {
		t.Error("an uploaded locale must start uninstalled")
	}
	if fe != `{"admin.locales":"Sprachen","common.cancel":"Abbrechen"}` || be != germanJSON {
		t.Errorf("stored frontend = %s, backend = %s", fe, be)
	}
}

func TestUploadLocale_Rejects(t *testing.T) {
	validTS := formFile{"frontend_file", "de.ts", germanTS}
	validJSON := formFile{"backend_file", "de.json", germanJSON}
	tests := []struct {
		name   string
		fields map[string]string
		files  []formFile
		want   int
	}{
		{"missing name", map[string]string{"code": "de-DE"}, []formFile{validTS, validJSON}, http.StatusBadRequest},
		{"bad code", map[string]string{"human_name": "D", "code": "de DE<"}, []formFile{validTS, validJSON}, http.StatusBadRequest},
		{"missing backend file", map[string]string{"human_name": "D", "code": "de-DE"}, []formFile{validTS}, http.StatusBadRequest},
		{"unparseable ts", map[string]string{"human_name": "D", "code": "de-DE"}, []formFile{{"frontend_file", "de.ts", "export const T = { a: 'b' };"}, validJSON}, http.StatusBadRequest},
		{"invalid json", map[string]string{"human_name": "D", "code": "de-DE"}, []formFile{validTS, {"backend_file", "de.json", "{"}}, http.StatusBadRequest},
		{"backend name is not a language", map[string]string{"human_name": "D", "code": "de-DE"}, []formFile{{"frontend_file", "german.ts", germanTS}, {"backend_file", "german.json", germanJSON}}, http.StatusBadRequest},
		{"different base names", map[string]string{"human_name": "D", "code": "de-DE"}, []formFile{validTS, {"backend_file", "fr.json", germanJSON}}, http.StatusBadRequest},
		{"unsafe file name", map[string]string{"human_name": "D", "code": "de-DE"}, []formFile{{"frontend_file", "de\r\nX.ts", germanTS}, validJSON}, http.StatusBadRequest},
		{"existing code", map[string]string{"human_name": "Russian again", "code": "ru-RU"}, []formFile{validTS, validJSON}, http.StatusConflict},
		{"existing file name", map[string]string{"human_name": "Russian again", "code": "ru-UA"}, []formFile{{"frontend_file", "ru.ts", germanTS}, {"backend_file", "ru.json", germanJSON}}, http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLocaleFixture(t)
			expectStatus(t, f.doForm(t, "/admin/locale/upload", f.admin, tt.fields, tt.files...), tt.want)
			if n := f.count(t, "SELECT COUNT(*) FROM locales"); n != 2 {
				t.Errorf("%d locales after a rejected upload, want 2", n)
			}
		})
	}
}

func TestReuploadLocale_TakesEffectImmediately(t *testing.T) {
	f := newLocaleFixture(t)
	germanID := f.addLocale(t, "de-DE", "de", true, `{"admin.locales": "Alt"}`, germanJSON)
	if got := f.translations(t, "de-DE")["admin.locales"]; got != "Alt" {
		t.Fatalf("before reupload: %q", got)
	}
	if got := Services.T(Services.NewLocalizer(f.db, "de"), "date.today"); got != "Heute" {
		t.Fatalf("backend string before reupload: %q", got)
	}

	w := f.doForm(t, fmt.Sprintf("/admin/locale/%d/reupload", germanID), f.admin, nil,
		formFile{"frontend_file", "anything.ts", germanTS}, formFile{"backend_file", "anything.json", `{"date.today": "Heute!"}`})
	expectStatus(t, w, http.StatusOK)

	if got := f.translations(t, "de-DE")["admin.locales"]; got != "Sprachen" {
		t.Errorf("frontend string after reupload = %q, want Sprachen", got)
	}
	if got := Services.T(Services.NewLocalizer(f.db, "de"), "date.today"); got != "Heute!" {
		t.Errorf("backend string after reupload = %q, want Heute!", got)
	}
}

func TestReuploadLocale_Rejects(t *testing.T) {
	tests := []struct {
		name  string
		id    func(germanID int) int
		files []formFile
		want  int
	}{
		{"no files", func(id int) int { return id }, nil, http.StatusBadRequest},
		{"unparseable ts", func(id int) int { return id }, []formFile{{"frontend_file", "de.ts", "nope"}}, http.StatusBadRequest},
		{"invalid json", func(id int) int { return id }, []formFile{{"backend_file", "de.json", "{"}}, http.StatusBadRequest},
		{"unknown locale", func(id int) int { return id + 100 }, []formFile{{"frontend_file", "de.ts", germanTS}}, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLocaleFixture(t)
			germanID := f.addLocale(t, "de-DE", "de", false, `{"a":"b"}`, germanJSON)
			expectStatus(t, f.doForm(t, fmt.Sprintf("/admin/locale/%d/reupload", tt.id(germanID)), f.admin, nil, tt.files...), tt.want)
		})
	}
}

// Backend strings come from the shipped file until the forum uploads its own, which then win key by key.
func TestBackendStrings_ForumOverridesShipped(t *testing.T) {
	f := newLocaleFixture(t)
	if got := Services.T(Services.NewLocalizer(f.db, "ru-RU"), "date.today"); got != "Сегодня" {
		t.Fatalf("shipped ru date.today = %q", got)
	}

	f.exec(t, "UPDATE locales SET backend_translations = ? WHERE id = ?", `{"date.today": "Нынче"}`, russianLocaleID)
	Services.InvalidateLocales(f.db)

	localizer := Services.NewLocalizer(f.db, "ru-RU")
	if got := Services.T(localizer, "date.today"); got != "Нынче" {
		t.Errorf("overridden date.today = %q", got)
	}
	if got := Services.T(localizer, "date.yesterday"); got != "Вчера" {
		t.Errorf("date.yesterday = %q, want the shipped text", got)
	}
	f.exec(t, "UPDATE users SET interface_language = 'ru-RU' WHERE id = ?", f.member)
	locale := Services.GetUserLocale(f.member, f.db)
	if got := Services.T(locale.Localizer(), "date.today"); got != "Нынче" {
		t.Errorf("UserLocale localizer date.today = %q", got)
	}
}

func TestInstallLocale_Idempotent(t *testing.T) {
	f := newLocaleFixture(t)
	for i := 0; i < 2; i++ {
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/locale/%d/install", russianLocaleID), f.admin, nil), http.StatusOK)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM locales WHERE is_installed = 1"); n != 2 {
		t.Errorf("%d installed locales, want 2", n)
	}
}

func TestLocaleLifecycle_Rules(t *testing.T) {
	tests := []struct {
		name string
		path func(germanID int) string
		want int
	}{
		{"uninstall default", func(int) string { return fmt.Sprintf("/admin/locale/%d/uninstall", englishLocaleID) }, http.StatusForbidden},
		{"delete default", func(int) string { return fmt.Sprintf("/admin/locale/%d/delete", englishLocaleID) }, http.StatusForbidden},
		{"delete installed", func(int) string { return fmt.Sprintf("/admin/locale/%d/delete", russianLocaleID) }, http.StatusConflict},
		{"install unknown", func(id int) string { return fmt.Sprintf("/admin/locale/%d/install", id+100) }, http.StatusNotFound},
		{"bad id", func(int) string { return "/admin/locale/abc/install" }, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLocaleFixture(t)
			germanID := f.addLocale(t, "de-DE", "de", false, `{"a":"b"}`, "")
			expectStatus(t, f.do(t, "POST", tt.path(germanID), f.admin, nil), tt.want)
		})
	}
}

func TestDeleteLocale_RemovesRowAndKeepsShippedFiles(t *testing.T) {
	f := newLocaleFixture(t)
	f.exec(t, "UPDATE locales SET is_installed = 0 WHERE id = ?", russianLocaleID)

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/locale/%d/delete", russianLocaleID), f.admin, nil), http.StatusOK)

	if n := f.count(t, "SELECT COUNT(*) FROM locales WHERE id = ?", russianLocaleID); n != 0 {
		t.Error("locale row still present")
	}
	for _, name := range []string{"ru.ts", "ru.json"} {
		if _, err := os.Stat("../locales/" + name); err != nil {
			t.Errorf("shipped %s was removed: %v", name, err)
		}
	}
}

func TestDownloadLocaleFile(t *testing.T) {
	f := newLocaleFixture(t)
	germanID := f.addLocale(t, "de-DE", "de", false, `{"admin.locales":"Sprachen"}`, germanJSON)
	shippedRU, err := os.ReadFile("../locales/ru.ts")
	if err != nil {
		t.Fatalf("reading shipped ru.ts: %v", err)
	}
	tests := []struct {
		name, path, wantBody, wantFile string
	}{
		{"shipped frontend", fmt.Sprintf("/admin/locale/%d/download/frontend", russianLocaleID), string(shippedRU), "ru.ts"},
		{"forum frontend", fmt.Sprintf("/admin/locale/%d/download/frontend", germanID), "export const TRANSLATIONS_DE = {\n  \"admin.locales\": \"Sprachen\"\n};\n", "de.ts"},
		{"forum backend", fmt.Sprintf("/admin/locale/%d/download/backend", germanID), germanJSON, "de.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", tt.path, f.admin, nil)
			expectStatus(t, w, http.StatusOK)
			if w.Body.String() != tt.wantBody {
				t.Errorf("body = %q, want %q", w.Body.String(), tt.wantBody)
			}
			if cd := w.Header().Get("Content-Disposition"); cd != "attachment; filename="+tt.wantFile {
				t.Errorf("Content-Disposition = %q", cd)
			}
		})
	}
}

func TestDownloadLocaleFile_MissingFile(t *testing.T) {
	f := newLocaleFixture(t)
	id := f.addLocale(t, "eo", "eo", false, "", "")
	expectStatus(t, f.do(t, "GET", fmt.Sprintf("/admin/locale/%d/download/frontend", id), f.admin, nil), http.StatusNotFound)
}
