package test

import (
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// Masks are not in any subforum: only the role layer and the mask right apply.
func TestMaskEndpoints_Access(t *testing.T) {
	type caller func(t *testing.T, f *fixture, maskID int) int
	grantee := func(onMask bool) caller {
		return func(t *testing.T, f *fixture, maskID int) int {
			id := f.addUser(t, "grantee", roleUser)
			target := maskID
			if !onMask {
				target = f.addMask(t, f.member, "Another")
			}
			f.grantEntity(t, Services.SubjectUser, id, Services.EntityMask, Services.ActionEdit, Services.ScopeOne, target)
			return id
		}
	}
	tests := []struct {
		name   string
		caller caller
		want   int
	}{
		{"unauthenticated", func(*testing.T, *fixture, int) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(_ *testing.T, f *fixture, _ int) int { return f.noRole }, http.StatusForbidden},
		{"owner", func(_ *testing.T, f *fixture, _ int) int { return f.member }, http.StatusOK},
		{"another member", func(t *testing.T, f *fixture, _ int) int { return f.addUser(t, "other", roleUser) }, http.StatusForbidden},
		{"member granted this mask", grantee(true), http.StatusOK},
		{"member granted another mask", grantee(false), http.StatusForbidden},
		{"admin", func(_ *testing.T, f *fixture, _ int) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			maskID := f.addMask(t, f.member, "Masked")
			user := tt.caller(t, f, maskID)

			w := f.do(t, "POST", fmt.Sprintf("/mask/update/%d", maskID), user, map[string]interface{}{"signature": "changed"})
			expectStatus(t, w, tt.want)
			saved := f.count(t, "SELECT COUNT(*) FROM character_profile_base WHERE id = ? AND signature = 'changed'", maskID)
			if wantSaved := tt.want == http.StatusOK; (saved == 1) != wantSaved {
				t.Errorf("signature saved = %v, want %v", saved == 1, wantSaved)
			}

			// An allowed upload without a file fails validation instead.
			wantAvatar := tt.want
			if wantAvatar == http.StatusOK {
				wantAvatar = http.StatusBadRequest
			}
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/mask/%d/avatar", maskID), user, nil), wantAvatar)
		})
	}
}

func TestMaskEndpoints_NotFound(t *testing.T) {
	f := newFixture(t)
	characterID, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")
	profileID := f.queryInt(t, "SELECT id FROM character_profile_base WHERE character_id = ?", characterID)
	// A character profile is not a mask.
	for _, id := range []int{999999, profileID} {
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/mask/update/%d", id), f.admin, map[string]interface{}{"signature": "x"}), http.StatusNotFound)
	}
}

func TestCreateMask_Access(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(f *fixture)
		caller func(f *fixture) int
		want   int
	}{
		{"unauthenticated", func(*fixture) {}, func(*fixture) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(*fixture) {}, func(f *fixture) int { return f.noRole }, http.StatusForbidden},
		{"member", func(*fixture) {}, func(f *fixture) int { return f.member }, http.StatusCreated},
		{"member after create was taken from members", func(f *fixture) {
			f.revokeRoleEntity(t, roleUser, Services.EntityMask, Services.ScopeAll, Services.ActionCreate)
		}, func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"member given create personally", func(f *fixture) {
			f.revokeRoleEntity(t, roleUser, Services.EntityMask, Services.ScopeAll, Services.ActionCreate)
			f.grantEntity(t, Services.SubjectUser, f.member, Services.EntityMask, Services.ActionCreate, Services.ScopeAll, 0)
		}, func(f *fixture) int { return f.member }, http.StatusCreated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tt.setup(f)
			w := f.do(t, "POST", "/mask/create", tt.caller(f), map[string]interface{}{"mask_name": "New"})
			expectStatus(t, w, tt.want)
			created := f.count(t, "SELECT COUNT(*) FROM character_profile_base WHERE mask_name = 'New'")
			if wantCreated := tt.want == http.StatusCreated; (created == 1) != wantCreated {
				t.Errorf("mask created = %v, want %v", created == 1, wantCreated)
			}
		})
	}
}

type profileFlags struct{ canEdit, canManageAccess bool }

func decodeProfileFlags(t *testing.T, body []byte) profileFlags {
	t.Helper()
	var got struct {
		CanEdit         *bool `json:"can_edit"`
		CanManageAccess *bool `json:"can_manage_access"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decoding profile: %v", err)
	}
	return profileFlags{got.CanEdit != nil && *got.CanEdit, got.CanManageAccess != nil && *got.CanManageAccess}
}

func TestGetMask_AccessFlags(t *testing.T) {
	tests := []struct {
		name   string
		viewer func(t *testing.T, f *fixture, maskID int) int
		want   profileFlags
	}{
		{"anonymous", func(*testing.T, *fixture, int) int { return 0 }, profileFlags{}},
		{"owner", func(_ *testing.T, f *fixture, _ int) int { return f.member }, profileFlags{true, true}},
		{"another member", func(t *testing.T, f *fixture, _ int) int { return f.addUser(t, "other", roleUser) }, profileFlags{}},
		{"admin", func(_ *testing.T, f *fixture, _ int) int { return f.admin }, profileFlags{true, true}},
		{"member granted edit", func(t *testing.T, f *fixture, maskID int) int {
			id := f.addUser(t, "grantee", roleUser)
			f.grantEntity(t, Services.SubjectUser, id, Services.EntityMask, Services.ActionEdit, Services.ScopeOne, maskID)
			return id
		}, profileFlags{canEdit: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			maskID := f.addMask(t, f.member, "Masked")
			w := f.do(t, "GET", fmt.Sprintf("/mask/%d", maskID), tt.viewer(t, f, maskID), nil)
			expectStatus(t, w, http.StatusOK)
			if got := decodeProfileFlags(t, w.Body.Bytes()); got != tt.want {
				t.Errorf("flags = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// One load of the viewer's rights must still tell masks apart by their one-off grants.
func TestGetUserMasks_PerMaskGrants(t *testing.T) {
	f := newFixture(t)
	granted := f.addMask(t, f.member, "Granted")
	f.addMask(t, f.member, "Other")
	viewer := f.addUser(t, "grantee", roleUser)
	f.grantEntity(t, Services.SubjectUser, viewer, Services.EntityMask, Services.ActionEdit, Services.ScopeOne, granted)

	w := f.do(t, "GET", fmt.Sprintf("/user-masks/%d", f.member), viewer, nil)
	expectStatus(t, w, http.StatusOK)
	var masks []struct {
		ID      int   `json:"id"`
		CanEdit *bool `json:"can_edit"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &masks); err != nil {
		t.Fatalf("decoding masks: %v", err)
	}
	if len(masks) != 2 {
		t.Fatalf("got %d masks, want 2", len(masks))
	}
	for _, m := range masks {
		want := m.ID == granted
		if m.CanEdit == nil || *m.CanEdit != want {
			t.Errorf("mask %d can_edit = %v, want %v", m.ID, m.CanEdit, want)
		}
	}
}

func TestGetCharacterProfile_AccessFlags(t *testing.T) {
	tests := []struct {
		name     string
		subforum func(f *fixture) int
		viewer   func(t *testing.T, f *fixture, profileID int) int
		want     profileFlags
	}{
		{"anonymous", func(f *fixture) int { return f.subA }, func(*testing.T, *fixture, int) int { return 0 }, profileFlags{}},
		{"owner", func(f *fixture) int { return f.subA }, func(_ *testing.T, f *fixture, _ int) int { return f.member }, profileFlags{true, true}},
		{"another member", func(f *fixture) int { return f.subA }, func(t *testing.T, f *fixture, _ int) int { return f.addUser(t, "other", roleUser) }, profileFlags{}},
		{"admin", func(f *fixture) int { return f.subB }, func(_ *testing.T, f *fixture, _ int) int { return f.admin }, profileFlags{true, true}},
		{"member granted edit", func(f *fixture) int { return f.subA }, func(t *testing.T, f *fixture, profileID int) int {
			id := f.addUser(t, "grantee", roleUser)
			f.grantEntity(t, Services.SubjectUser, id, Services.EntityCharacterProfile, Services.ActionEdit, Services.ScopeOne, profileID)
			return id
		}, profileFlags{canEdit: true}},
		// Members cannot read subB, so even the owner gets no rights there.
		{"owner without read access to the sheet's subforum", func(f *fixture) int { return f.subB }, func(_ *testing.T, f *fixture, _ int) int { return f.member }, profileFlags{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			characterID, _ := f.addCharacter(t, tt.subforum(f), f.member, "Erzulie")
			profileID := f.queryInt(t, "SELECT id FROM character_profile_base WHERE character_id = ?", characterID)
			w := f.do(t, "GET", fmt.Sprintf("/character-profile/get/%d", characterID), tt.viewer(t, f, profileID), nil)
			expectStatus(t, w, http.StatusOK)
			if got := decodeProfileFlags(t, w.Body.Bytes()); got != tt.want {
				t.Errorf("flags = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestInitEntityPermissions_ConvertsProfileAndMaskPermissions(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "DELETE FROM entity_permissions WHERE entity_type IN ('character_profile', 'mask')")
	f.exec(t, "DELETE FROM global_settings WHERE setting_name IN ('entity_permissions_seeded_character_profile', 'entity_permissions_seeded_mask')")
	f.grantBackendPermission(t, roleUser, "edit_others_character_profiles")
	f.grantBackendPermission(t, roleUser, "edit_others_masks")

	if err := Services.InitEntityPermissions(f.db); err != nil {
		t.Fatalf("InitEntityPermissions: %v", err)
	}
	checks := []struct {
		role               int
		entityType, action string
		scope              string
		want               int
	}{
		{roleUser, "character_profile", "edit", "all", 1},
		{roleAdmin, "character_profile", "edit", "all", 0}, // replaced by the holders
		{roleUser, "character_profile", "edit", "own", 1},  // default
		{roleUser, "mask", "edit", "all", 1},
		{roleAdmin, "mask", "edit", "all", 0},
		{roleUser, "mask", "create", "all", 1}, // no legacy key: default
	}
	for _, c := range checks {
		if got := roleGrantCount(t, f, c.role, c.entityType, c.action, c.scope); got != c.want {
			t.Errorf("role %d %s %s %s: %d grants, want %d", c.role, c.entityType, c.action, c.scope, got, c.want)
		}
	}
	if n := f.count(t, "SELECT COUNT(*) FROM role_permission WHERE type = 3 AND permission IN ('edit_others_character_profiles', 'edit_others_masks')"); n != 0 {
		t.Errorf("%d legacy rows left, want 0", n)
	}
}
