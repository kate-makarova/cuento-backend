package test

import (
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// grantBackendPermission gives a role a backend (type 3) permission such as edit_others_user_data.
func (f *fixture) grantBackendPermission(t *testing.T, roleID int, permission string) {
	t.Helper()
	f.exec(t, "INSERT INTO role_permission (role_id, type, permission) VALUES (?, 3, ?)", roleID, permission)
}

func (f *fixture) addMask(t *testing.T, ownerID int, name string) int {
	t.Helper()
	return f.insert(t, "INSERT INTO character_profile_base (user_id, is_mask, mask_name) VALUES (?, true, ?)", ownerID, name)
}

func TestUpdateUserData_Access(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *fixture) int
		want  int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"member without the permission", func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"admin", func(f *fixture) int { return f.admin }, http.StatusOK},
		{"member whose role was granted the permission", func(f *fixture) int {
			f.grantBackendPermission(t, roleUser, "edit_others_user_data")
			return f.member
		}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			target := f.addUser(t, "target", roleUser)
			w := f.do(t, "POST", fmt.Sprintf("/user/update/%d", target), tt.setup(f), map[string]interface{}{"avatar": "https://example.com/new.png"})
			expectStatus(t, w, tt.want)
			saved := f.count(t, "SELECT COUNT(*) FROM users WHERE id = ? AND avatar = 'https://example.com/new.png'", target)
			if wantSaved := tt.want == http.StatusOK; (saved == 1) != wantSaved {
				t.Errorf("avatar saved = %v, want %v", saved == 1, wantSaved)
			}
		})
	}
}

func TestUpdateUserData_Fields(t *testing.T) {
	f := newFixture(t)
	target := f.addUser(t, "target", roleUser)
	path := fmt.Sprintf("/user/update/%d", target)

	w := f.do(t, "POST", path, f.admin, map[string]interface{}{
		"username": "  New Name  ", "avatar": "https://example.com/a.png", "signature": "[b]sig[/b]",
	})
	expectStatus(t, w, http.StatusOK)
	var username, avatar string
	var signature sql.NullString
	if err := f.db.QueryRow("SELECT username, avatar, signature FROM users WHERE id = ?", target).Scan(&username, &avatar, &signature); err != nil {
		t.Fatalf("reading user: %v", err)
	}
	if username != "New Name" || avatar != "https://example.com/a.png" || signature.String != "[b]sig[/b]" {
		t.Errorf("user = (%q, %q, %q), want trimmed name, new avatar and signature", username, avatar, signature.String)
	}

	w = f.do(t, "POST", path, f.admin, map[string]interface{}{"signature": nil})
	expectStatus(t, w, http.StatusOK)
	if n := f.count(t, "SELECT COUNT(*) FROM users WHERE id = ? AND signature IS NULL", target); n != 1 {
		t.Errorf("signature not cleared by null")
	}
	if n := f.count(t, "SELECT COUNT(*) FROM users WHERE id = ? AND username = 'New Name'", target); n != 1 {
		t.Errorf("username changed although it was not sent")
	}
}

func TestUpdateUserData_Validation(t *testing.T) {
	tests := []struct {
		name     string
		target   func(f *fixture) int
		body     map[string]interface{}
		want     int
		wantText string
	}{
		{"username too short", func(f *fixture) int { return f.addUser(t, "target", roleUser) }, map[string]interface{}{"username": " a "}, http.StatusBadRequest, "2 to 255 characters"},
		{"username of another user", func(f *fixture) int { return f.addUser(t, "target", roleUser) }, map[string]interface{}{"username": "member"}, http.StatusConflict, "already taken"},
		{"unchanged username", func(f *fixture) int { return f.addUser(t, "target", roleUser) }, map[string]interface{}{"username": "target"}, http.StatusOK, ""},
		{"unknown user", func(f *fixture) int { return 999999 }, map[string]interface{}{"username": "whoever"}, http.StatusNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.do(t, "POST", fmt.Sprintf("/user/update/%d", tt.target(f)), f.admin, tt.body)
			expectStatus(t, w, tt.want)
			if tt.wantText != "" && !strings.Contains(w.Body.String(), tt.wantText) {
				t.Errorf("body = %s, want it to contain %q", w.Body.String(), tt.wantText)
			}
		})
	}
}

// The upload tests send no file: a 400 "avatar file is required" means the
// permission check passed.
func TestUploadOtherUserAvatar_Access(t *testing.T) {
	tests := []struct {
		name   string
		user   func(f *fixture) int
		target func(f *fixture, target int) int
		want   int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, func(f *fixture, target int) int { return target }, http.StatusUnauthorized},
		{"member without the permission", func(f *fixture) int { return f.member }, func(f *fixture, target int) int { return target }, http.StatusForbidden},
		{"admin", func(f *fixture) int { return f.admin }, func(f *fixture, target int) int { return target }, http.StatusBadRequest},
		{"admin, unknown user", func(f *fixture) int { return f.admin }, func(f *fixture, target int) int { return 999999 }, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			target := f.addUser(t, "target", roleUser)
			w := f.do(t, "POST", fmt.Sprintf("/user/%d/avatar", tt.target(f, target)), tt.user(f), nil)
			expectStatus(t, w, tt.want)
			if tt.want == http.StatusBadRequest && !strings.Contains(w.Body.String(), "avatar file is required") {
				t.Errorf("body = %s, want the missing-file error", w.Body.String())
			}
		})
	}
}

func TestUpdateMask_Access(t *testing.T) {
	tests := []struct {
		name string
		user func(f *fixture) int
		want int
	}{
		{"owner", func(f *fixture) int { return f.member }, http.StatusOK},
		{"another member", func(f *fixture) int { return f.addUser(t, "other", roleUser) }, http.StatusForbidden},
		{"admin", func(f *fixture) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			maskID := f.addMask(t, f.member, "Masked")
			w := f.do(t, "POST", fmt.Sprintf("/mask/update/%d", maskID), tt.user(f), map[string]interface{}{"signature": "changed"})
			expectStatus(t, w, tt.want)
			saved := f.count(t, "SELECT COUNT(*) FROM character_profile_base WHERE id = ? AND signature = 'changed'", maskID)
			if wantSaved := tt.want == http.StatusOK; (saved == 1) != wantSaved {
				t.Errorf("signature saved = %v, want %v", saved == 1, wantSaved)
			}
		})
	}
}

func TestUploadProfileAvatars_Access(t *testing.T) {
	tests := []struct {
		name string
		path func(f *fixture) string
		user func(f *fixture) int
		want int
	}{
		{"mask owner", func(f *fixture) string { return fmt.Sprintf("/mask/%d/avatar", f.addMask(t, f.member, "M")) }, func(f *fixture) int { return f.member }, http.StatusBadRequest},
		{"mask, another member", func(f *fixture) string { return fmt.Sprintf("/mask/%d/avatar", f.addMask(t, f.member, "M")) }, func(f *fixture) int { return f.addUser(t, "other", roleUser) }, http.StatusForbidden},
		{"mask, admin", func(f *fixture) string { return fmt.Sprintf("/mask/%d/avatar", f.addMask(t, f.member, "M")) }, func(f *fixture) int { return f.admin }, http.StatusBadRequest},
		{"unknown mask", func(f *fixture) string { return "/mask/999999/avatar" }, func(f *fixture) int { return f.admin }, http.StatusNotFound},
		{"character profile owner", func(f *fixture) string {
			id, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")
			return fmt.Sprintf("/character-profile/%d/avatar", id)
		}, func(f *fixture) int { return f.member }, http.StatusBadRequest},
		{"character profile, another member", func(f *fixture) string {
			id, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")
			return fmt.Sprintf("/character-profile/%d/avatar", id)
		}, func(f *fixture) int { return f.addUser(t, "other", roleUser) }, http.StatusForbidden},
		{"character profile, admin", func(f *fixture) string {
			id, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")
			return fmt.Sprintf("/character-profile/%d/avatar", id)
		}, func(f *fixture) int { return f.admin }, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.do(t, "POST", tt.path(f), tt.user(f), nil)
			expectStatus(t, w, tt.want)
		})
	}
}

func TestGetUserProfile_EditFlags(t *testing.T) {
	type flags struct{ userData, masks, profiles, signature bool }
	tests := []struct {
		name   string
		viewer func(f *fixture) int
		want   flags
	}{
		{"anonymous", func(f *fixture) int { return 0 }, flags{}},
		{"owner", func(f *fixture) int { return f.member }, flags{masks: true, profiles: true}},
		{"another member", func(f *fixture) int { return f.addUser(t, "other", roleUser) }, flags{}},
		{"admin", func(f *fixture) int { return f.admin }, flags{userData: true, masks: true, profiles: true, signature: true}},
		{"member granted edit on all character profiles", func(f *fixture) int {
			other := f.addUser(t, "other", roleUser)
			f.grantEntity(t, Services.SubjectUser, other, Services.EntityCharacterProfile, Services.ActionEdit, Services.ScopeAll, 0)
			return other
		}, flags{profiles: true}},
		{"member granted edit on one character profile only", func(f *fixture) int {
			other := f.addUser(t, "other", roleUser)
			characterID, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")
			profileID := f.queryInt(t, "SELECT id FROM character_profile_base WHERE character_id = ?", characterID)
			f.grantEntity(t, Services.SubjectUser, other, Services.EntityCharacterProfile, Services.ActionEdit, Services.ScopeOne, profileID)
			return other
		}, flags{}},
		{"member granted edit on all masks", func(f *fixture) int {
			other := f.addUser(t, "other", roleUser)
			f.grantEntity(t, Services.SubjectUser, other, Services.EntityMask, Services.ActionEdit, Services.ScopeAll, 0)
			return other
		}, flags{masks: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.exec(t, "UPDATE users SET signature = 'my sig' WHERE id = ?", f.member)
			w := f.do(t, "GET", fmt.Sprintf("/user/profile/%d", f.member), tt.viewer(f), nil)
			expectStatus(t, w, http.StatusOK)
			var got struct {
				CanEditUserData          bool    `json:"can_edit_user_data"`
				CanEditMasks             bool    `json:"can_edit_masks"`
				CanEditCharacterProfiles bool    `json:"can_edit_character_profiles"`
				Signature                *string `json:"signature"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("decoding profile: %v", err)
			}
			gotFlags := flags{got.CanEditUserData, got.CanEditMasks, got.CanEditCharacterProfiles, got.Signature != nil}
			if gotFlags != tt.want {
				t.Errorf("flags = %+v, want %+v", gotFlags, tt.want)
			}
		})
	}
}

func TestGetUserMasks_CanEdit(t *testing.T) {
	tests := []struct {
		name   string
		viewer func(f *fixture) int
		want   bool
	}{
		{"owner", func(f *fixture) int { return f.member }, true},
		{"another member", func(f *fixture) int { return f.addUser(t, "other", roleUser) }, false},
		{"admin", func(f *fixture) int { return f.admin }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.addMask(t, f.member, "Masked")
			w := f.do(t, "GET", fmt.Sprintf("/user-masks/%d", f.member), tt.viewer(f), nil)
			expectStatus(t, w, http.StatusOK)
			var masks []struct {
				CanEdit *bool `json:"can_edit"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &masks); err != nil {
				t.Fatalf("decoding masks: %v", err)
			}
			if len(masks) != 1 || masks[0].CanEdit == nil || *masks[0].CanEdit != tt.want {
				t.Errorf("masks = %+v, want one mask with can_edit %v", masks, tt.want)
			}
		})
	}
}
