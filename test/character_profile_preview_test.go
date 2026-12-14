package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestValidateBBCode_Errors(t *testing.T) {
	t.Parallel()
	profile := Services.ProfileForbiddenBBTags
	tests := []struct {
		name      string
		text      string
		forbidden []string
		wantCode  string // "" = valid
		wantTag   string
	}{
		{"plain text", "Just words.", profile, "", ""},
		{"balanced nesting", "[b][i]x[/i][/b]", profile, "", ""},
		{"tag with value", "[url=https://example.com]link[/url]", profile, "", ""},
		{"upper case tags", "[B]x[/b]", profile, "", ""},
		{"list with li items", "[list][li]a[/li][li]b[/li][/list]", profile, "", ""},
		{"unknown tag is text", "[ooc]out of character", profile, "", ""},
		{"brackets with symbols are text", "[Tom & Jerry] and [it's]", profile, "", ""},
		{"unclosed tag", "[b]bold", profile, "unclosed", "b"},
		{"inner tag left open", "[quote][b]x[/quote]", profile, "unclosed", "b"},
		{"crossed tags", "[b][i]x[/b][/i]", profile, "unclosed", "i"},
		{"stray closing tag", "text[/b]", profile, "unexpected_close", "b"},
		{"video", "[video]https://example.com/v[/video]", profile, "forbidden", "video"},
		{"audio", "[audio]https://example.com/a.mp3[/audio]", profile, "forbidden", "audio"},
		{"code", "[code]x[/code]", profile, "forbidden", "code"},
		{"spoiler", "[spoiler]x[/spoiler]", profile, "forbidden", "spoiler"},
		{"npc", "[npc id=3]", profile, "forbidden", "npc"},
		{"hide", "[hide]x[/hide]", profile, "forbidden", "hide"},
		{"list star item", "[list][*]a[/list]", profile, "forbidden", "*"},
		{"insert-post", "[insert-post=5]", profile, "forbidden", "insert-post"},
		{"forbidden nested in valid tag", "[b][code]x[/code][/b]", profile, "forbidden", "code"},
		{"forbidden closing tag only", "x[/spoiler]", profile, "forbidden", "spoiler"},
		{"forbidden after a structural error", "[/i] [spoiler]x[/spoiler]", profile, "forbidden", "spoiler"},
		{"tag allowed when not forbidden", "[spoiler]x[/spoiler]", nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Services.ValidateBBCode(tt.text, tt.forbidden)
			if tt.wantCode == "" {
				if got != nil {
					t.Errorf("ValidateBBCode(%q) = %+v, want nil", tt.text, *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("ValidateBBCode(%q) = nil, want %s [%s]", tt.text, tt.wantCode, tt.wantTag)
			}
			if got.Code != tt.wantCode || got.Tag != tt.wantTag {
				t.Errorf("ValidateBBCode(%q) = %s [%s], want %s [%s]", tt.text, got.Code, got.Tag, tt.wantCode, tt.wantTag)
			}
		})
	}
}

func TestRenderProfileFields_Values(t *testing.T) {
	t.Parallel()
	config := []Entities.CustomFieldConfig{
		{MachineFieldName: "bio", FieldType: "text"},
		{MachineFieldName: "class", FieldType: "select", Options: map[string]string{"1": "Mage"}},
		{MachineFieldName: "age", FieldType: "int"},
	}
	fields := Services.RenderProfileFields(config, map[string]interface{}{
		"bio":   "[b]Hi[/b]",
		"class": float64(1),
		"other": "not in config",
	})

	if got := fields["bio"].ContentHtml; got != "<b>Hi</b>" {
		t.Errorf("bio html = %q, want %q", got, "<b>Hi</b>")
	}
	if class, ok := fields["class"].Content.(map[string]interface{}); !ok || class["value"] != "Mage" {
		t.Errorf("class content = %v, want the Mage option", fields["class"].Content)
	}
	if _, ok := fields["age"]; ok {
		t.Errorf("age has no value and should be left out")
	}
	if _, ok := fields["other"]; ok {
		t.Errorf("fields outside the config should be left out")
	}
}

// setProfileConfig makes "bio" a BBCode text field and "note" a plain short text field.
func (f *fixture) setProfileConfig(t *testing.T) {
	t.Helper()
	f.exec(t, `UPDATE custom_field_config SET config = ? WHERE entity_type = 'character_profile'`,
		`[{"machine_field_name":"bio","human_field_name":"Bio","field_type":"text","content_field_type":"long_text","order":1},`+
			`{"machine_field_name":"note","human_field_name":"Note","field_type":"varchar(255)","content_field_type":"short_text","order":2}]`)
}

func decodeProfile(t *testing.T, body []byte) Entities.CharacterProfile {
	t.Helper()
	var profile Entities.CharacterProfile
	if err := json.Unmarshal(body, &profile); err != nil {
		t.Fatalf("decoding profile: %v", err)
	}
	return profile
}

func TestPreviewCharacterProfile_RendersFields(t *testing.T) {
	f := newFixture(t)
	f.setProfileConfig(t)
	characterID, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")
	shown := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('Court', 0, true, 0)")
	hidden := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('Secret', 0, false, 0)")
	f.exec(t, "INSERT INTO character_faction (character_id, faction_id) VALUES (?, ?), (?, ?)", characterID, shown, characterID, hidden)

	w := f.do(t, "POST", "/character-profile/preview", f.member, map[string]interface{}{
		"character_id":  characterID,
		"avatar":        "https://example.com/a.png",
		"signature":     "[i]sig[/i]",
		"custom_fields": map[string]interface{}{"bio": map[string]interface{}{"content": "[b]Hi[/b]"}, "note": map[string]interface{}{"content": "[b]raw"}},
	})
	expectStatus(t, w, http.StatusOK)
	profile := decodeProfile(t, w.Body.Bytes())

	if profile.CharacterName != "Erzulie" {
		t.Errorf("character name = %q, want Erzulie", profile.CharacterName)
	}
	if bio := profile.CustomFields.CustomFields["bio"]; bio.ContentHtml != "<b>Hi</b>" || bio.BBCodeError != nil {
		t.Errorf("bio = %+v, want rendered HTML and no error", bio)
	}
	// Short text is not BBCode, so an unclosed tag there is not an error.
	if note := profile.CustomFields.CustomFields["note"]; note.BBCodeError != nil {
		t.Errorf("note error = %+v, want none", *note.BBCodeError)
	}
	if profile.SignatureHtml == nil || !strings.Contains(*profile.SignatureHtml, "<i>sig</i>") {
		t.Errorf("signature html = %v, want it to contain <i>sig</i>", profile.SignatureHtml)
	}
	if len(profile.Factions) != 1 || profile.Factions[0].Name != "Court" {
		t.Errorf("factions = %+v, want only Court", profile.Factions)
	}
}

func TestPreviewCharacterProfile_InvalidBBCode(t *testing.T) {
	f := newFixture(t)
	f.setProfileConfig(t)
	characterID, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")

	w := f.do(t, "POST", "/character-profile/preview", f.member, map[string]interface{}{
		"character_id":  characterID,
		"signature":     "[b]never closed",
		"custom_fields": map[string]interface{}{"bio": map[string]interface{}{"content": "[spoiler]x[/spoiler]"}},
	})
	expectStatus(t, w, http.StatusOK)
	profile := decodeProfile(t, w.Body.Bytes())

	bio := profile.CustomFields.CustomFields["bio"]
	if bio.BBCodeError == nil || bio.BBCodeError.Code != "forbidden" || bio.BBCodeError.Tag != "spoiler" {
		t.Fatalf("bio error = %+v, want forbidden [spoiler]", bio.BBCodeError)
	}
	if want := "The [spoiler] tag is not allowed in profiles."; bio.BBCodeError.Message != want {
		t.Errorf("bio error message = %q, want %q", bio.BBCodeError.Message, want)
	}
	if bio.ContentHtml != "" {
		t.Errorf("bio html = %q, want empty when there is an error", bio.ContentHtml)
	}
	if profile.SignatureError == nil || profile.SignatureError.Code != "unclosed" || profile.SignatureError.Tag != "b" {
		t.Errorf("signature error = %+v, want unclosed [b]", profile.SignatureError)
	}
	if profile.SignatureHtml != nil {
		t.Errorf("signature html = %q, want none when there is an error", *profile.SignatureHtml)
	}
}

func TestPreviewCharacterProfile_Mask(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, "POST", "/character-profile/preview", f.member, map[string]interface{}{
		"character_id": nil,
		"mask_name":    "Masked",
		"signature":    "",
	})
	expectStatus(t, w, http.StatusOK)
	profile := decodeProfile(t, w.Body.Bytes())
	if profile.IsMask == nil || !*profile.IsMask || profile.MaskName == nil || *profile.MaskName != "Masked" {
		t.Errorf("profile = %+v, want mask named Masked", profile)
	}
	if len(profile.Factions) != 0 {
		t.Errorf("mask factions = %+v, want none", profile.Factions)
	}
}

func TestPreviewCharacterProfile_BadRequests(t *testing.T) {
	tests := []struct {
		name string
		body interface{}
		want int
	}{
		{"unknown character", map[string]interface{}{"character_id": 999999}, http.StatusNotFound},
		{"invalid body", map[string]interface{}{"signature": 5}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.do(t, "POST", "/character-profile/preview", f.member, tt.body)
			expectStatus(t, w, tt.want)
		})
	}
}

func TestPreviewCharacterProfile_Access(t *testing.T) {
	tests := []struct {
		name string
		user func(f *fixture) int
		want int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(f *fixture) int { return f.noRole }, http.StatusForbidden},
		{"member", func(f *fixture) int { return f.member }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.do(t, "POST", "/character-profile/preview", tt.user(f), map[string]interface{}{"mask_name": "M"})
			expectStatus(t, w, tt.want)
		})
	}
}

func TestSaveCharacterProfile_ForbiddenTags(t *testing.T) {
	tests := []struct {
		name string
		body map[string]interface{}
		want int
	}{
		{"forbidden tag in signature", map[string]interface{}{"signature": "[spoiler]x[/spoiler]"}, http.StatusBadRequest},
		{"forbidden tag in text field", map[string]interface{}{"custom_fields": map[string]interface{}{"bio": map[string]interface{}{"content": "[code]x[/code]"}}}, http.StatusBadRequest},
		{"forbidden tag in short text is allowed", map[string]interface{}{"signature": "ok", "custom_fields": map[string]interface{}{"note": map[string]interface{}{"content": "[code]"}}}, http.StatusOK},
		{"unclosed tag still saves", map[string]interface{}{"signature": "[b]open"}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.setProfileConfig(t)
			// PatchEntity needs the field's columns in the main and flattened tables.
			f.exec(t, "ALTER TABLE character_profile_main ADD COLUMN bio TEXT NULL, ADD COLUMN note VARCHAR(255) NULL")
			f.exec(t, "ALTER TABLE character_profile_flattened ADD COLUMN bio TEXT NULL, ADD COLUMN note VARCHAR(255) NULL")
			characterID, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")

			w := f.do(t, "POST", fmt.Sprintf("/character-profile/update/%d", characterID), f.member, tt.body)
			expectStatus(t, w, tt.want)
			if tt.want == http.StatusBadRequest {
				if !strings.Contains(w.Body.String(), "is not allowed in profiles") {
					t.Errorf("body = %s, want the forbidden tag message", w.Body.String())
				}
				if n := f.count(t, "SELECT COUNT(*) FROM character_profile_base WHERE character_id = ? AND signature IS NOT NULL", characterID); n != 0 {
					t.Errorf("rejected save still wrote the signature")
				}
			}
		})
	}
}

func TestSaveMask_ForbiddenTags(t *testing.T) {
	f := newFixture(t)
	f.setProfileConfig(t)
	maskID := f.insert(t, "INSERT INTO character_profile_base (user_id, is_mask, mask_name) VALUES (?, true, 'Masked')", f.member)

	w := f.do(t, "POST", fmt.Sprintf("/mask/update/%d", maskID), f.member, map[string]interface{}{"signature": "[hide]x[/hide]"})
	expectStatus(t, w, http.StatusBadRequest)

	w = f.do(t, "POST", "/mask/create", f.member, map[string]interface{}{
		"mask_name":     "New",
		"custom_fields": map[string]interface{}{"bio": map[string]interface{}{"content": "[video]v[/video]"}},
	})
	expectStatus(t, w, http.StatusBadRequest)
	if n := f.count(t, "SELECT COUNT(*) FROM character_profile_base WHERE mask_name = 'New'"); n != 0 {
		t.Errorf("rejected mask was created")
	}
}

func TestCharacterProfileUpdate_Access(t *testing.T) {
	tests := []struct {
		name     string
		subforum func(f *fixture) int
		user     func(f *fixture) int
		want     int
	}{
		{"unauthenticated", func(f *fixture) int { return f.subA }, func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(f *fixture) int { return f.subA }, func(f *fixture) int { return f.noRole }, http.StatusForbidden},
		{"owner", func(f *fixture) int { return f.subA }, func(f *fixture) int { return f.member }, http.StatusOK},
		{"another member", func(f *fixture) int { return f.subA }, func(f *fixture) int { return f.addUser(t, "other", roleUser) }, http.StatusForbidden},
		{"admin who is not the owner", func(f *fixture) int { return f.subA }, func(f *fixture) int { return f.admin }, http.StatusOK},
		// Entity rights need read access to the sheet's subforum: the member has none on subB.
		{"owner of a character in a subforum without read access", func(f *fixture) int { return f.subB }, func(f *fixture) int { return f.member }, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			characterID, _ := f.addCharacter(t, tt.subforum(f), f.member, "Erzulie")
			w := f.do(t, "POST", fmt.Sprintf("/character-profile/update/%d", characterID), tt.user(f), map[string]interface{}{"signature": "changed"})
			expectStatus(t, w, tt.want)
			saved := f.count(t, "SELECT COUNT(*) FROM character_profile_base WHERE character_id = ? AND signature = 'changed'", characterID)
			if wantSaved := tt.want == http.StatusOK; (saved == 1) != wantSaved {
				t.Errorf("signature saved = %v, want %v", saved == 1, wantSaved)
			}
		})
	}
}
