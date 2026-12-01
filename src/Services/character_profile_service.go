package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"fmt"

	"github.com/nicksnyder/go-i18n/v2/i18n"
)

// RenderProfileFields builds the display values for profile custom fields: text fields
// get BBCode compiled to HTML, select fields get their option labels. Fields missing
// from values are left out.
func RenderProfileFields(config []Entities.CustomFieldConfig, values map[string]interface{}) map[string]Entities.CustomFieldValue {
	fields := make(map[string]Entities.CustomFieldValue)
	for _, field := range config {
		val, ok := values[field.MachineFieldName]
		if !ok {
			continue
		}
		cfValue := Entities.CustomFieldValue{Content: val}
		if field.FieldType == "text" {
			if s, ok := val.(string); ok {
				cfValue.ContentHtml = ParseBBCode(s)
			}
		} else if field.FieldType == "select" && field.Options != nil {
			cfValue.Content = ResolveSelectField(val, field.Options)
		}
		fields[field.MachineFieldName] = cfValue
	}
	return fields
}

// GetProfileFactions returns the character's factions marked show_on_profile, top level first.
func GetProfileFactions(characterID int, db *sql.DB) ([]Entities.Faction, error) {
	rows, err := db.Query(`
		SELECT f.id, f.name, f.parent_id, f.level, f.description, f.icon, f.faction_status
		FROM character_faction cf
		JOIN factions f ON f.id = cf.faction_id
		WHERE f.show_on_profile = true AND cf.character_id = ?
		ORDER BY f.level ASC
	`, characterID)
	if err != nil {
		return nil, fmt.Errorf("loading profile factions for character %d: %w", characterID, err)
	}
	defer rows.Close()

	factions := []Entities.Faction{}
	for rows.Next() {
		var f Entities.Faction
		if err := rows.Scan(&f.Id, &f.Name, &f.ParentId, &f.Level, &f.Description, &f.Icon, &f.FactionStatus); err != nil {
			return nil, fmt.Errorf("scanning profile faction for character %d: %w", characterID, err)
		}
		factions = append(factions, f)
	}
	FillFactionSettingNames(factions, db)
	return factions, nil
}

// ProfilePreviewInput is the unsaved profile state sent from the edit page.
type ProfilePreviewInput struct {
	CharacterID *int // nil for masks
	MaskName    *string
	Avatar      *string
	Signature   string
	Values      map[string]interface{} // custom field machine name → raw content
}

// BuildCharacterProfilePreview renders an unsaved profile the way posts show it. Text
// fields and the signature that fail ValidateBBCode get a localized error instead of HTML.
func BuildCharacterProfilePreview(in ProfilePreviewInput, localizer *i18n.Localizer, db *sql.DB) (*Entities.CharacterProfile, error) {
	config, err := GetFieldConfig("character_profile", db)
	if err != nil {
		return nil, fmt.Errorf("loading character profile field config: %w", err)
	}

	profile := &Entities.CharacterProfile{
		CharacterId: in.CharacterID,
		MaskName:    in.MaskName,
		Avatar:      in.Avatar,
		Factions:    []Entities.Faction{},
	}
	isMask := in.CharacterID == nil
	profile.IsMask = &isMask

	if in.CharacterID != nil {
		if err := db.QueryRow("SELECT name FROM character_base WHERE id = ?", *in.CharacterID).Scan(&profile.CharacterName); err != nil {
			return nil, fmt.Errorf("loading name of character %d: %w", *in.CharacterID, err)
		}
		if profile.Factions, err = GetProfileFactions(*in.CharacterID, db); err != nil {
			return nil, err
		}
	}

	fields := RenderProfileFields(config, in.Values)
	for _, field := range config {
		cfValue, ok := fields[field.MachineFieldName]
		if !ok || field.FieldType != "text" {
			continue
		}
		if s, ok := cfValue.Content.(string); ok {
			if bbErr := ValidateBBCode(s, ProfileForbiddenBBTags); bbErr != nil {
				LocalizeBBCodeError(bbErr, localizer)
				cfValue.BBCodeError = bbErr
				cfValue.ContentHtml = ""
				fields[field.MachineFieldName] = cfValue
			}
		}
	}
	profile.CustomFields = Entities.CustomFieldEntity{CustomFields: fields, FieldConfig: config}

	profile.Signature = &in.Signature
	if bbErr := ValidateBBCode(in.Signature, ProfileForbiddenBBTags); bbErr != nil {
		LocalizeBBCodeError(bbErr, localizer)
		profile.SignatureError = bbErr
	} else {
		domain, _ := GetGlobalSetting("domain", db)
		sigHtml := LinkifyURLs(ParseBBCode(in.Signature), domain, db)
		profile.SignatureHtml = &sigHtml
	}
	return profile, nil
}

// FindProfileForbiddenTag returns the first forbidden tag in the profile's text fields
// or signature, or nil. Unclosed tags are not checked here: they don't block saving.
func FindProfileForbiddenTag(values map[string]interface{}, signature string, db *sql.DB) (*Entities.BBCodeError, error) {
	config, err := GetFieldConfig("character_profile", db)
	if err != nil {
		return nil, fmt.Errorf("loading character profile field config: %w", err)
	}
	texts := []string{signature}
	for _, field := range config {
		if field.FieldType != "text" {
			continue
		}
		if s, ok := values[field.MachineFieldName].(string); ok {
			texts = append(texts, s)
		}
	}
	for _, text := range texts {
		if bbErr := ValidateBBCode(text, ProfileForbiddenBBTags); bbErr != nil && bbErr.Code == "forbidden" {
			return bbErr, nil
		}
	}
	return nil, nil
}
