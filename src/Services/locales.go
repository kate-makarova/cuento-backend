package Services

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"cuento-backend/src/Logging"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

// A locale's translations come from two places. The files shipped in i18nLocalesDir (en.ts/en.json,
// ru.ts/ru.json) are shared by every forum and update with each release. A forum's own upload or
// reupload is stored in its locales row (frontend_translations, backend_translations) and overrides
// the shipped strings key by key, so keys added by later releases still reach that forum.
// The frontend fetches the installed list and the active locale's strings at runtime, so installing
// a language needs no rebuild.

// DefaultLocaleCode is the language the frontend templates are written in. It is never served as
// translations: the frontend shows its inline text instead.
const DefaultLocaleCode = "en-CA"

var (
	ErrLocaleNotFound   = errors.New("locale not found")
	ErrLocaleExists     = errors.New("a locale with this code or file name already exists")
	ErrLocaleProtected  = errors.New("the default locale cannot be uninstalled or deleted")
	ErrLocaleInstalled  = errors.New("uninstall the locale before deleting it")
	ErrLocaleFileAbsent = errors.New("locale file not found")
)

// angularLocaleKeys are the language prefixes the frontend bundles Angular locale data for
// (ANGULAR_LOCALES in main.ts). Dates and numbers in other languages use English formatting.
var angularLocaleKeys = map[string]bool{
	"ru": true, "zh": true, "zh-Hans": true, "zh-Hant": true,
	"de": true, "fr": true, "es": true, "pt": true, "it": true,
	"ja": true, "ko": true, "pl": true, "uk": true, "tr": true,
	"ar": true,
}

// LocaleItem is a locale as the admin page and the language pickers list it.
type LocaleItem struct {
	Id               int    `json:"id"`
	HumanName        string `json:"human_name"`
	Code             string `json:"code"`
	FrontEndFileName string `json:"front_end_file_name"`
	BackEndFileName  string `json:"back_end_file_name"`
	IsInstalled      bool   `json:"is_installed"`
}

// LocaleUpload is a validated new locale: its frontend strings parsed from the .ts file and its
// backend message file as uploaded.
type LocaleUpload struct {
	HumanName        string
	Code             string
	FrontEndFileName string
	BackEndFileName  string
	Frontend         map[string]string
	Backend          []byte
}

type localeCache struct {
	sync.Mutex
	bundle       *i18n.Bundle
	script       *CachedPayload
	translations map[string]*CachedPayload
}

type localeRow struct {
	LocaleItem
	frontend sql.NullString
	backend  sql.NullString
}

// runtimeLocale is one entry of window.__cuentoLocales.
type runtimeLocale struct {
	Code          string   `json:"code"`
	LangPrefixes  []string `json:"langPrefixes"`
	AngularLocale string   `json:"angularLocale,omitempty"`
}

var trailingComma = regexp.MustCompile(`,(\s*)}$`)

// ParseFrontendLocaleFile reads the strings of a frontend locale file, which has the shape
// `export const TRANSLATIONS_XX = { "key": "text", ... };`.
func ParseFrontendLocaleFile(content []byte) (map[string]string, error) {
	text := string(content)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start == -1 || end < start {
		return nil, errors.New("no { ... } object found")
	}
	object := trailingComma.ReplaceAllString(text[start:end+1], "$1}")
	var translations map[string]string
	if err := json.Unmarshal([]byte(object), &translations); err != nil {
		return nil, fmt.Errorf("the object must hold only \"key\": \"text\" pairs: %w", err)
	}
	return translations, nil
}

// RenderFrontendLocaleFile writes translations back in the frontend locale file format, keys sorted.
func RenderFrontendLocaleFile(fileName string, translations map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(translations); err != nil {
		return nil, fmt.Errorf("encoding translations: %w", err)
	}
	base := strings.TrimSuffix(filepath.Base(fileName), filepath.Ext(fileName))
	name := "TRANSLATIONS_" + strings.ToUpper(strings.ReplaceAll(base, "-", "_"))
	object := strings.TrimRight(buf.String(), "\n")
	return []byte("export const " + name + " = " + object + ";\n"), nil
}

// ValidateBackendLocaleFile checks that content is a message file go-i18n can load under fileName,
// whose base name must be a language tag (ru.json, de.json).
func ValidateBackendLocaleFile(fileName string, content []byte) error {
	file, err := newEmptyBundle().ParseMessageFileBytes(content, fileName)
	if err != nil {
		return fmt.Errorf("invalid backend locale file: %w", err)
	}
	// go-i18n accepts any name and files messages it cannot match to a language under "und".
	if file.Tag == language.Und {
		return fmt.Errorf("invalid backend locale file: %s does not name a language, e.g. de.json", fileName)
	}
	return nil
}

// ListLocales returns every locale of the forum, installed or not.
func ListLocales(db *sql.DB) ([]LocaleItem, error) {
	rows, err := db.Query("SELECT id, human_name, code, front_end_file_name, back_end_file_name, is_installed FROM locales ORDER BY id ASC")
	if err != nil {
		return nil, fmt.Errorf("loading locales: %w", err)
	}
	defer rows.Close()

	locales := []LocaleItem{}
	for rows.Next() {
		var l LocaleItem
		if err := rows.Scan(&l.Id, &l.HumanName, &l.Code, &l.FrontEndFileName, &l.BackEndFileName, &l.IsInstalled); err != nil {
			return nil, fmt.Errorf("scanning locale: %w", err)
		}
		locales = append(locales, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("loading locales: %w", err)
	}
	return locales, nil
}

// CreateLocale stores an uploaded locale, not installed.
func CreateLocale(db *sql.DB, upload LocaleUpload) (int64, error) {
	var exists bool
	err := db.QueryRow(
		"SELECT EXISTS(SELECT 1 FROM locales WHERE code = ? OR front_end_file_name = ? OR back_end_file_name = ?)",
		upload.Code, upload.FrontEndFileName, upload.BackEndFileName,
	).Scan(&exists)
	if err != nil {
		return 0, fmt.Errorf("checking locale %s: %w", upload.Code, err)
	}
	if exists {
		return 0, ErrLocaleExists
	}

	frontend, err := json.Marshal(upload.Frontend)
	if err != nil {
		return 0, fmt.Errorf("encoding frontend translations: %w", err)
	}
	res, err := db.Exec(
		"INSERT INTO locales (human_name, code, front_end_file_name, back_end_file_name, is_installed, frontend_translations, backend_translations) VALUES (?, ?, ?, ?, 0, ?, ?)",
		upload.HumanName, upload.Code, upload.FrontEndFileName, upload.BackEndFileName, string(frontend), string(upload.Backend),
	)
	if err != nil {
		return 0, fmt.Errorf("inserting locale %s: %w", upload.Code, err)
	}
	InvalidateLocales(db)
	return res.LastInsertId()
}

// UpdateLocaleTranslations replaces the forum's frontend strings, backend messages, or both; a nil
// argument leaves that part unchanged.
func UpdateLocaleTranslations(db *sql.DB, id int, frontend map[string]string, backend []byte) error {
	var sets []string
	var args []any
	if frontend != nil {
		encoded, err := json.Marshal(frontend)
		if err != nil {
			return fmt.Errorf("encoding frontend translations: %w", err)
		}
		sets = append(sets, "frontend_translations = ?")
		args = append(args, string(encoded))
	}
	if backend != nil {
		sets = append(sets, "backend_translations = ?")
		args = append(args, string(backend))
	}
	if len(sets) == 0 {
		return nil
	}
	if _, err := GetLocale(db, id); err != nil {
		return err
	}
	args = append(args, id)
	if _, err := db.Exec("UPDATE locales SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...); err != nil {
		return fmt.Errorf("updating locale %d: %w", id, err)
	}
	InvalidateLocales(db)
	return nil
}

// SetLocaleInstalled makes a locale available to users or withdraws it. It is idempotent.
func SetLocaleInstalled(db *sql.DB, id int, installed bool) (LocaleItem, error) {
	locale, err := GetLocale(db, id)
	if err != nil {
		return LocaleItem{}, err
	}
	if !installed && locale.Code == DefaultLocaleCode {
		return LocaleItem{}, ErrLocaleProtected
	}
	if _, err := db.Exec("UPDATE locales SET is_installed = ? WHERE id = ?", installed, id); err != nil {
		return LocaleItem{}, fmt.Errorf("updating locale %d: %w", id, err)
	}
	InvalidateLocales(db)
	locale.IsInstalled = installed
	return locale, nil
}

// DeleteLocale removes an uninstalled locale and the forum's translations for it. Shipped files
// stay on disk: other forums use them.
func DeleteLocale(db *sql.DB, id int) (LocaleItem, error) {
	locale, err := GetLocale(db, id)
	if err != nil {
		return LocaleItem{}, err
	}
	if locale.Code == DefaultLocaleCode {
		return LocaleItem{}, ErrLocaleProtected
	}
	if locale.IsInstalled {
		return LocaleItem{}, ErrLocaleInstalled
	}
	if _, err := db.Exec("DELETE FROM locales WHERE id = ?", id); err != nil {
		return LocaleItem{}, fmt.Errorf("deleting locale %d: %w", id, err)
	}
	InvalidateLocales(db)
	return locale, nil
}

// GetLocaleFile returns a locale's frontend (.ts) or backend (.json) file as the forum uses it: its
// own upload if there is one, else the shipped file.
func GetLocaleFile(db *sql.DB, id int, frontend bool) (string, []byte, error) {
	row, err := findLocaleRow(db, id)
	if err != nil {
		return "", nil, err
	}
	if frontend {
		if row.frontend.Valid {
			var translations map[string]string
			if err := json.Unmarshal([]byte(row.frontend.String), &translations); err != nil {
				return "", nil, fmt.Errorf("decoding frontend translations of locale %d: %w", id, err)
			}
			content, err := RenderFrontendLocaleFile(row.FrontEndFileName, translations)
			return row.FrontEndFileName, content, err
		}
		content, err := readShippedLocaleFile(row.FrontEndFileName)
		return row.FrontEndFileName, content, err
	}
	if row.backend.Valid {
		return row.BackEndFileName, []byte(row.backend.String), nil
	}
	content, err := readShippedLocaleFile(row.BackEndFileName)
	return row.BackEndFileName, content, err
}

func readShippedLocaleFile(fileName string) ([]byte, error) {
	content, err := os.ReadFile(filepath.Join(i18nLocalesDir, filepath.Base(fileName)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrLocaleFileAbsent
	}
	if err != nil {
		return nil, fmt.Errorf("reading locale file %s: %w", fileName, err)
	}
	return content, nil
}

// GetLocale returns one locale, or ErrLocaleNotFound.
func GetLocale(db *sql.DB, id int) (LocaleItem, error) {
	row, err := findLocaleRow(db, id)
	return row.LocaleItem, err
}

func findLocaleRow(db *sql.DB, id int) (localeRow, error) {
	var r localeRow
	err := db.QueryRow(
		"SELECT id, human_name, code, front_end_file_name, back_end_file_name, is_installed, frontend_translations, backend_translations FROM locales WHERE id = ?", id,
	).Scan(&r.Id, &r.HumanName, &r.Code, &r.FrontEndFileName, &r.BackEndFileName, &r.IsInstalled, &r.frontend, &r.backend)
	if errors.Is(err, sql.ErrNoRows) {
		return localeRow{}, ErrLocaleNotFound
	}
	if err != nil {
		return localeRow{}, fmt.Errorf("loading locale %d: %w", id, err)
	}
	return r, nil
}

func loadLocaleRows(db *sql.DB) ([]localeRow, error) {
	rows, err := db.Query("SELECT id, human_name, code, front_end_file_name, back_end_file_name, is_installed, frontend_translations, backend_translations FROM locales ORDER BY id ASC")
	if err != nil {
		return nil, fmt.Errorf("loading locales: %w", err)
	}
	defer rows.Close()

	var result []localeRow
	for rows.Next() {
		var r localeRow
		if err := rows.Scan(&r.Id, &r.HumanName, &r.Code, &r.FrontEndFileName, &r.BackEndFileName, &r.IsInstalled, &r.frontend, &r.backend); err != nil {
			return nil, fmt.Errorf("scanning locale: %w", err)
		}
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("loading locales: %w", err)
	}
	return result, nil
}

// InvalidateLocales drops the forum's cached bundle, locale list and translations; the next use
// rebuilds them from the database.
func InvalidateLocales(db *sql.DB) {
	site := SiteFor(db)
	if site == nil {
		return
	}
	cache := &site.locales
	cache.Lock()
	cache.bundle = nil
	cache.script = nil
	cache.translations = nil
	cache.Unlock()
}

// siteBundle returns the backend messages of db's forum: shipped messages with the forum's own
// uploads on top. It falls back to the shipped messages when the forum's cannot be built.
func siteBundle(db *sql.DB) *i18n.Bundle {
	site := SiteFor(db)
	if site == nil {
		return shippedBundle
	}
	cache := &site.locales
	cache.Lock()
	defer cache.Unlock()
	if cache.bundle != nil {
		return cache.bundle
	}
	bundle, err := buildSiteBundle(db)
	if err != nil {
		Logging.Errorf(site.Name, "[i18n] building the forum's messages: %v", err)
		return shippedBundle
	}
	cache.bundle = bundle
	return bundle
}

func buildSiteBundle(db *sql.DB) (*i18n.Bundle, error) {
	bundle, err := newShippedBundle()
	if err != nil {
		return nil, err
	}
	rows, err := loadLocaleRows(db)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if !r.backend.Valid {
			continue
		}
		if _, err := bundle.ParseMessageFileBytes([]byte(r.backend.String), r.BackEndFileName); err != nil {
			Logging.Warnf(InstanceOf(db), "[i18n] skipping uploaded %s: %v", r.BackEndFileName, err)
		}
	}
	return bundle, nil
}

// GetLocalesScript returns the script that hands the forum's installed languages to the frontend
// as window.__cuentoLocales.
func GetLocalesScript(db *sql.DB) (*CachedPayload, error) {
	cache := &SiteFor(db).locales
	cache.Lock()
	defer cache.Unlock()
	if cache.script != nil {
		return cache.script, nil
	}
	rows, err := loadLocaleRows(db)
	if err != nil {
		return nil, err
	}
	locales := []runtimeLocale{}
	for _, r := range rows {
		if r.IsInstalled && r.Code != DefaultLocaleCode {
			locales = append(locales, newRuntimeLocale(r.Code))
		}
	}
	// json.Marshal escapes <, >, & and U+2028/2029, so the JSON is a safe JavaScript literal.
	payload, err := json.Marshal(locales)
	if err != nil {
		return nil, fmt.Errorf("encoding locales: %w", err)
	}
	script, err := NewCachedPayload([]byte("window.__cuentoLocales=" + string(payload) + ";\n"))
	if err != nil {
		return nil, err
	}
	cache.script = script
	return script, nil
}

func newRuntimeLocale(code string) runtimeLocale {
	prefix := strings.ToLower(strings.SplitN(code, "-", 2)[0])
	l := runtimeLocale{Code: code, LangPrefixes: []string{prefix}}
	if angularLocaleKeys[prefix] {
		l.AngularLocale = prefix
	}
	return l
}

// GetLocaleTranslations returns the frontend strings of an installed locale as a JSON object:
// the shipped file's strings with the forum's own on top.
func GetLocaleTranslations(db *sql.DB, code string) (*CachedPayload, error) {
	cache := &SiteFor(db).locales
	cache.Lock()
	defer cache.Unlock()
	if payload, ok := cache.translations[code]; ok {
		return payload, nil
	}
	rows, err := loadLocaleRows(db)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Code != code || !r.IsInstalled || r.Code == DefaultLocaleCode {
			continue
		}
		translations, err := mergedFrontendTranslations(r)
		if err != nil {
			return nil, err
		}
		body, err := json.Marshal(translations)
		if err != nil {
			return nil, fmt.Errorf("encoding translations of %s: %w", code, err)
		}
		payload, err := NewCachedPayload(body)
		if err != nil {
			return nil, err
		}
		if cache.translations == nil {
			cache.translations = map[string]*CachedPayload{}
		}
		cache.translations[code] = payload
		return payload, nil
	}
	return nil, ErrLocaleNotFound
}

func mergedFrontendTranslations(r localeRow) (map[string]string, error) {
	translations := map[string]string{}
	shipped, err := readShippedLocaleFile(r.FrontEndFileName)
	switch {
	case err == nil:
		if translations, err = ParseFrontendLocaleFile(shipped); err != nil {
			return nil, fmt.Errorf("parsing shipped %s: %w", r.FrontEndFileName, err)
		}
	case !errors.Is(err, ErrLocaleFileAbsent):
		return nil, err
	}
	if r.frontend.Valid {
		var own map[string]string
		if err := json.Unmarshal([]byte(r.frontend.String), &own); err != nil {
			return nil, fmt.Errorf("decoding frontend translations of %s: %w", r.Code, err)
		}
		for key, text := range own {
			translations[key] = text
		}
	}
	return translations, nil
}
