package test

import (
	"crypto/sha256"
	"cuento-backend/src/Services"
	"fmt"
	"net/http"
	"testing"
)

// Wiping an account used to leave its user_role rows behind, so every permission matrix save
// tried to queue a refresh for the missing user and failed on the foreign key.
func TestWipeUser_DeletesRoles(t *testing.T) {
	tests := []struct {
		name string
		wipe func(t *testing.T, f *fixture)
	}{
		{"admin deletes the user", func(t *testing.T, f *fixture) {
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/user/delete/%d", f.member), f.admin, nil), http.StatusOK)
		}},
		{"user wipes their own account", func(t *testing.T, f *fixture) {
			f.exec(t, "INSERT INTO recovery_codes (user_id, recovery_code) VALUES (?, ?)", f.member, fmt.Sprintf("%x", sha256.Sum256([]byte("WIPE-ME"))))
			expectStatus(t, f.do(t, "POST", "/user/wipe", 0, map[string]string{"recovery_code": "WIPE-ME"}), http.StatusOK)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if n := f.count(t, "SELECT COUNT(*) FROM user_role WHERE user_id = ?", f.member); n == 0 {
				t.Fatalf("fixture member has no roles to delete")
			}
			adminRoles := f.count(t, "SELECT COUNT(*) FROM user_role WHERE user_id = ?", f.admin)

			tt.wipe(t, f)

			if n := f.count(t, "SELECT COUNT(*) FROM user_role WHERE user_id = ?", f.member); n != 0 {
				t.Errorf("%d user_role rows left for the wiped user, want 0", n)
			}
			if n := f.count(t, "SELECT COUNT(*) FROM user_role WHERE user_id = ?", f.admin); n != adminRoles {
				t.Errorf("admin has %d roles after the wipe, want %d", n, adminRoles)
			}
		})
	}
}

func TestRoleHolderIDs_SkipsMissingUsers(t *testing.T) {
	f := newFixture(t)
	const missingUser = 9999
	f.exec(t, "INSERT INTO user_role (user_id, role_id) VALUES (?, ?)", missingUser, roleUser)

	ids, err := Services.RoleHolderIDs(f.db)
	if err != nil {
		t.Fatalf("RoleHolderIDs: %v", err)
	}
	found := map[int]bool{}
	for _, id := range ids {
		found[id] = true
	}
	if found[missingUser] {
		t.Errorf("missing user %d returned as a role holder", missingUser)
	}
	for _, id := range []int{f.member, f.admin} {
		if !found[id] {
			t.Errorf("user %d with a role not returned, got %v", id, ids)
		}
	}
}

// A leftover role row of a missing user must not stop the save or the refresh of real users.
func TestUpdatePermissionMatrix_LeftoverRoleOfMissingUser(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "INSERT INTO user_role (user_id, role_id) VALUES (9999, ?)", roleUser)

	expectStatus(t, f.do(t, "POST", "/permission-matrix/update", f.admin, map[string]interface{}{"permissions": permissionStrings(t, f)}), http.StatusOK)

	if n := f.count(t, "SELECT COUNT(*) FROM pending_user_refresh WHERE user_id = ?", f.member); n != 1 {
		t.Errorf("offline member has %d queued refreshes, want 1", n)
	}
}
