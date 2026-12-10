package Services

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cuento-backend/src/Logging"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

// i18nLocalesDir holds the locale files shipped with the backend (en.json, ru.json, en.ts, ru.ts).
// They are shared by every forum and never written at runtime; a forum's own uploads live in its
// locales table and are layered on top (see locales.go).
var i18nLocalesDir string

// shippedBundle holds only the shipped backend messages. It serves code that has no forum to ask
// (a retired site's background job) and forums whose bundle could not be built.
var shippedBundle *i18n.Bundle

// InitI18n loads the shipped backend messages from localesDir.
func InitI18n(localesDir string) error {
	i18nLocalesDir = localesDir
	bundle, err := newShippedBundle()
	if err != nil {
		return err
	}
	shippedBundle = bundle
	return nil
}

func newShippedBundle() (*i18n.Bundle, error) {
	bundle := newEmptyBundle()
	entries, err := os.ReadDir(i18nLocalesDir)
	if err != nil {
		return nil, fmt.Errorf("reading locales directory: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			if _, err := bundle.LoadMessageFile(filepath.Join(i18nLocalesDir, entry.Name())); err != nil {
				Logging.Warnf("", "[i18n] skipping %s: %v", entry.Name(), err)
			}
		}
	}
	return bundle, nil
}

func newEmptyBundle() *i18n.Bundle {
	bundle := i18n.NewBundle(language.English)
	bundle.RegisterUnmarshalFunc("json", json.Unmarshal)
	return bundle
}

func GetUserLanguage(userID int, db *sql.DB) string {
	if userID == 0 {
		return "en"
	}
	var lang sql.NullString
	if err := db.QueryRow("SELECT interface_language FROM users WHERE id = ?", userID).Scan(&lang); err != nil || !lang.Valid || lang.String == "" {
		return "en"
	}
	return lang.String
}

// NewLocalizer returns a localizer for lang over the backend messages of db's forum.
func NewLocalizer(db *sql.DB, lang string) *i18n.Localizer {
	return i18n.NewLocalizer(siteBundle(db), lang, "en")
}

func T(localizer *i18n.Localizer, messageID string) string {
	msg, err := localizer.Localize(&i18n.LocalizeConfig{MessageID: messageID})
	if err != nil {
		return messageID
	}
	return msg
}

func TData(localizer *i18n.Localizer, messageID string, data map[string]interface{}) string {
	msg, err := localizer.Localize(&i18n.LocalizeConfig{
		MessageID:    messageID,
		TemplateData: data,
	})
	if err != nil {
		return messageID
	}
	return msg
}

func TPlural(localizer *i18n.Localizer, messageID string, count int, data map[string]interface{}) string {
	msg, err := localizer.Localize(&i18n.LocalizeConfig{
		MessageID:    messageID,
		PluralCount:  count,
		TemplateData: data,
	})
	if err != nil {
		return messageID
	}
	return msg
}
