package test

import (
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func fetchUserList(t *testing.T, f *fixture, path string, userID int) []Controllers.UserListItem {
	t.Helper()
	w := f.do(t, "GET", path, userID, nil)
	expectStatus(t, w, http.StatusOK)
	var users []Controllers.UserListItem
	if err := json.Unmarshal(w.Body.Bytes(), &users); err != nil {
		t.Fatalf("decoding user list: %v", err)
	}
	return users
}

func usernames(users []Controllers.UserListItem) []string {
	names := []string{}
	for _, u := range users {
		names = append(names, u.Username)
	}
	return names
}

func TestGetUserList_ArchivedFilter(t *testing.T) {
	tests := []struct {
		name string
		path string
		want []string
	}{
		{"archived and banned users hidden by default", "/user/list", []string{"admin", "guest-role", "member"}},
		{"flag other than true keeps them hidden", "/user/list?include_archived=1", []string{"admin", "guest-role", "member"}},
		{"include_archived shows archived and banned users", "/user/list?include_archived=true", []string{"admin", "banned", "guest-role", "member", "no-role"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			// no-role archived their own account; banned was banned by an admin (same status).
			f.exec(t, "UPDATE users SET user_status = ?, archive_date = NOW(), archive_reason = 'User''s decision' WHERE id = ?", Entities.ArchivedUser, f.noRole)
			banned := f.addUser(t, "banned")
			f.exec(t, "UPDATE users SET user_status = ?, archive_date = NOW(), archive_reason = 'spam' WHERE id = ?", Entities.ArchivedUser, banned)

			got := usernames(fetchUserList(t, f, tt.path, 0))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("users = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetUserList_ActiveCharactersPerUser(t *testing.T) {
	f := newFixture(t)
	f.addCharacter(t, f.subA, f.member, "Zed")
	f.addCharacter(t, f.subA, f.member, "Anna")
	retired, _ := f.addCharacter(t, f.subA, f.member, "Retired")
	f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.InactiveCharacter, retired)
	f.addCharacter(t, f.subA, f.admin, "Boss")
	f.exec(t, "UPDATE users SET user_status = ? WHERE id = ?", Entities.ArchivedUser, f.noRole)
	f.addCharacter(t, f.subA, f.noRole, "Ghost")

	want := map[string][]string{
		"admin":      {"Boss"},
		"guest-role": {},
		"member":     {"Anna", "Zed"},
		"no-role":    {"Ghost"},
	}
	for _, u := range fetchUserList(t, f, "/user/list?include_archived=true", 0) {
		names := []string{}
		for _, c := range u.Characters {
			names = append(names, c.Name)
		}
		if !reflect.DeepEqual(names, want[u.Username]) {
			t.Errorf("%s characters = %v, want %v", u.Username, names, want[u.Username])
		}
	}
}

func TestGetUserList_Access(t *testing.T) {
	tests := []struct {
		name string
		user func(f *fixture) int
	}{
		{"guest visitor", func(f *fixture) int { return 0 }},
		{"guest role", func(f *fixture) int { return f.guestUser }},
		{"member", func(f *fixture) int { return f.member }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if got := len(fetchUserList(t, f, "/user/list?include_archived=true", tt.user(f))); got != 4 {
				t.Errorf("got %d users, want 4", got)
			}
		})
	}
}
