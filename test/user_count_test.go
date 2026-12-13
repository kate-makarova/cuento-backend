package test

import (
	"crypto/sha256"
	"cuento-backend/src/Entities"
	"cuento-backend/src/EventHandlers"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

// Events.Subscribe is global, so the user-count handlers are registered once per run.
var registerUserCountHandlers sync.Once

const startUserCount = 10

func newUserCountFixture(t *testing.T) *fixture {
	t.Helper()
	registerUserCountHandlers.Do(EventHandlers.RegisterUserCountEventHandlers)
	f := newFixture(t)
	f.exec(t, "UPDATE global_stats SET stat_value = ? WHERE stat_name = 'total_user_number'", startUserCount)
	return f
}

// expectUserCount waits for the async handler; with want == startUserCount it gives
// a handler that should not fire time to show up, then checks nothing changed.
func expectUserCount(t *testing.T, f *fixture, want int) {
	t.Helper()
	count := func() int { return f.count(t, "SELECT stat_value FROM global_stats WHERE stat_name = 'total_user_number'") }
	if want == startUserCount {
		time.Sleep(300 * time.Millisecond)
		if got := count(); got != want {
			t.Errorf("total_user_number = %d, want %d (unchanged)", got, want)
		}
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	for count() != want {
		if time.Now().After(deadline) {
			t.Fatalf("total_user_number = %d, want %d", count(), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func archiveDirectly(t *testing.T, f *fixture, userID int) {
	t.Helper()
	f.exec(t, "UPDATE users SET user_status = ?, archive_date = NOW(), archive_reason = 'earlier' WHERE id = ?", Entities.ArchivedUser, userID)
}

func TestUserCount_StatusChanges(t *testing.T) {
	tests := []struct {
		name       string
		archived   bool // the target user is already archived/banned
		do         func(t *testing.T, f *fixture)
		wantStatus int
		wantCount  int
	}{
		{"archiving an active account", false, func(t *testing.T, f *fixture) {
			expectStatus(t, f.do(t, "POST", "/user/archive", f.member, nil), http.StatusOK)
		}, http.StatusOK, startUserCount - 1},
		{"banning an active user", false, func(t *testing.T, f *fixture) {
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/user/ban/%d", f.member), f.admin, map[string]string{"reason": "spam"}), http.StatusOK)
		}, http.StatusOK, startUserCount - 1},
		{"banning an already archived user", true, func(t *testing.T, f *fixture) {
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/user/ban/%d", f.member), f.admin, map[string]string{"reason": "spam"}), http.StatusOK)
		}, http.StatusOK, startUserCount},
		{"reactivating an archived user", true, func(t *testing.T, f *fixture) {
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/user/reactivate/%d", f.member), f.admin, nil), http.StatusOK)
		}, http.StatusOK, startUserCount + 1},
		{"reactivating an active user", false, func(t *testing.T, f *fixture) {
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/user/reactivate/%d", f.member), f.admin, nil), http.StatusOK)
		}, http.StatusOK, startUserCount},
		{"admin deleting an active user", false, func(t *testing.T, f *fixture) {
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/user/delete/%d", f.member), f.admin, nil), http.StatusOK)
		}, http.StatusOK, startUserCount - 1},
		{"admin deleting a banned user", true, func(t *testing.T, f *fixture) {
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/admin/user/delete/%d", f.member), f.admin, nil), http.StatusOK)
		}, http.StatusOK, startUserCount},
		{"user wiping their own active account", false, func(t *testing.T, f *fixture) {
			f.exec(t, "INSERT INTO recovery_codes (user_id, recovery_code) VALUES (?, ?)", f.member, fmt.Sprintf("%x", sha256.Sum256([]byte("WIPE-ME"))))
			expectStatus(t, f.do(t, "POST", "/user/wipe", 0, map[string]string{"recovery_code": "WIPE-ME"}), http.StatusOK)
		}, http.StatusOK, startUserCount - 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUserCountFixture(t)
			if tt.archived {
				archiveDirectly(t, f, f.member)
			}
			tt.do(t, f)
			expectUserCount(t, f, tt.wantCount)
		})
	}
}

func TestUserCount_MissingUser(t *testing.T) {
	f := newUserCountFixture(t)
	expectStatus(t, f.do(t, "POST", "/admin/user/ban/99999", f.admin, nil), http.StatusNotFound)
	expectStatus(t, f.do(t, "POST", "/admin/user/reactivate/99999", f.admin, nil), http.StatusNotFound)
	expectUserCount(t, f, startUserCount)
}

func TestUserStatusEndpoints_Access(t *testing.T) {
	tests := []struct {
		name string
		path string
		user func(f *fixture) int
		want int
	}{
		{"archive unauthenticated", "/user/archive", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"archive guest role", "/user/archive", func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"ban unauthenticated", "/admin/user/ban/%d", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"ban member", "/admin/user/ban/%d", func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"reactivate unauthenticated", "/admin/user/reactivate/%d", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"reactivate member", "/admin/user/reactivate/%d", func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"delete unauthenticated", "/admin/user/delete/%d", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"delete member", "/admin/user/delete/%d", func(f *fixture) int { return f.member }, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUserCountFixture(t)
			path := tt.path
			if path != "/user/archive" {
				path = fmt.Sprintf(tt.path, f.noRole)
			}
			expectStatus(t, f.do(t, "POST", path, tt.user(f), nil), tt.want)
			if got := f.count(t, "SELECT user_status FROM users WHERE id = ?", f.noRole); got != int(Entities.ActiveUser) {
				t.Errorf("user_status changed to %d by a rejected request", got)
			}
			expectUserCount(t, f, startUserCount)
		})
	}
}
