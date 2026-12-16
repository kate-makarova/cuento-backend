package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

const bioField = `{"id":0,"machine_field_name":"bio","human_field_name":"Bio","field_type":"text","content_field_type":"long_text","order":0}`

// The template editor saves the wrapped {fields, blocks, block_settings} format; installs and old
// forums still hold the legacy plain array. Both must parse.
var profileConfigFormats = []struct {
	name   string
	config string
}{
	{"legacy array", "[" + bioField + "]"},
	{"wrapped object", `{"fields":[` + bioField + `],"blocks":[],"block_settings":[]}`},
}

func TestGetEntityTemplateConfig_Formats(t *testing.T) {
	tests := []struct {
		name       string
		config     *string // nil: no row for the entity type; invalid JSON is refused by the column's CHECK
		wantFields []string
		wantErr    bool
	}{
		{"legacy array", &profileConfigFormats[0].config, []string{"bio"}, false},
		{"wrapped object", &profileConfigFormats[1].config, []string{"bio"}, false},
		{"empty legacy array", strPtr("[]"), nil, false},
		{"no row", nil, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.config == nil {
				f.exec(t, "DELETE FROM custom_field_config WHERE entity_type = 'character_profile'")
			} else {
				f.exec(t, "UPDATE custom_field_config SET config = ? WHERE entity_type = 'character_profile'", *tt.config)
			}

			got, err := Services.GetEntityTemplateConfig("character_profile", f.db)
			if (err != nil) != tt.wantErr {
				t.Fatalf("expected error %v, got %v", tt.wantErr, err)
			}
			var names []string
			for _, field := range got.FieldConfig {
				names = append(names, field.MachineFieldName)
			}
			if fmt.Sprint(names) != fmt.Sprint(tt.wantFields) {
				t.Errorf("expected fields %v, got %v", tt.wantFields, names)
			}
		})
	}
}

// Every post list (and the single-post loader) reads the character profile's custom fields with
// either config format; the wrapped one used to fail all of them with a 500.
func TestPostLists_ProfileConfigFormats(t *testing.T) {
	for _, format := range profileConfigFormats {
		t.Run(format.name, func(t *testing.T) {
			f := newFixture(t)
			// What saving a "bio" field in the template editor does to the schema and config.
			f.exec(t, "ALTER TABLE character_profile_flattened ADD COLUMN bio TEXT NULL")
			f.exec(t, "UPDATE custom_field_config SET config = ? WHERE entity_type = 'character_profile'", format.config)

			characterID, _ := f.addCharacter(t, f.subA, f.member, "Alba")
			var profileID int
			if err := f.db.QueryRow("SELECT id FROM character_profile_base WHERE character_id = ?", characterID).Scan(&profileID); err != nil {
				t.Fatalf("reading profile: %v", err)
			}
			f.exec(t, "INSERT INTO character_profile_flattened (entity_id, bio) VALUES (?, 'Raised by wolves') ON DUPLICATE KEY UPDATE bio = VALUES(bio)", profileID)
			topicID := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Crossroads")
			postID := f.insert(t, "INSERT INTO posts (topic_id, author_user_id, content, use_character_profile, character_profile_id) VALUES (?, ?, 'Hello', 1, ?)", topicID, f.member, profileID)

			paths := map[string]string{
				"topic posts":     fmt.Sprintf("/topic-posts/%d", topicID),
				"user posts":      fmt.Sprintf("/user-posts/%d", f.member),
				"character posts": fmt.Sprintf("/character-posts/%d", characterID),
			}
			for name, path := range paths {
				t.Run(name, func(t *testing.T) {
					w := f.do(t, "GET", path, f.member, nil)
					expectStatus(t, w, http.StatusOK)
					var body struct {
						Posts []Entities.Post `json:"posts"`
					}
					if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
						t.Fatalf("decoding posts: %v", err)
					}
					for _, p := range body.Posts {
						if p.Id == postID {
							expectBio(t, p.CharacterProfile)
							return
						}
					}
					t.Fatalf("post %d not in the response", postID)
				})
			}

			t.Run("single post", func(t *testing.T) {
				post, err := Services.GetPostByIdForUser(postID, f.member, f.db, false)
				if err != nil {
					t.Fatalf("loading post: %v", err)
				}
				expectBio(t, post.CharacterProfile)
			})
		})
	}
}

func expectBio(t *testing.T, profile *Entities.CharacterProfile) {
	t.Helper()
	if profile == nil {
		t.Fatal("post has no character profile")
	}
	bio, ok := profile.CustomFields.CustomFields["bio"]
	if !ok {
		t.Fatalf("profile has no bio field; fields: %v", profile.CustomFields.CustomFields)
	}
	if bio.Content != "Raised by wolves" {
		t.Errorf("expected bio %q, got %v", "Raised by wolves", bio.Content)
	}
}
