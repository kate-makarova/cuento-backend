package Services

import (
	"database/sql"
	"encoding/json"
	"os"
	"strings"

	"cuento-backend/src/Logging"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

var I18nBundle *i18n.Bundle
var i18nLocalesDir string

func InitI18n(localesDir string) error {
	i18nLocalesDir = localesDir
	return ReloadI18n()
}

func ReloadI18n() error {
	bundle := i18n.NewBundle(language.English)
	bundle.RegisterUnmarshalFunc("json", json.Unmarshal)

	entries, err := os.ReadDir(i18nLocalesDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			if _, err := bundle.LoadMessageFile(i18nLocalesDir + "/" + entry.Name()); err != nil {
				Logging.Warnf("", "[i18n] skipping %s: %v", entry.Name(), err)
			}
		}
	}

	I18nBundle = bundle
	return nil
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

func NewLocalizer(lang string) *i18n.Localizer {
	return i18n.NewLocalizer(I18nBundle, lang, "en")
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
