package test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cuento-backend/src/Services"
)

type directChatListEntry struct {
	ChatID                   int     `json:"chat_id"`
	Username                 string  `json:"username"`
	LastMessageDateLocalized *string `json:"last_message_date_localized"`
}

func (f *fixture) addDirectChat(t *testing.T, startDate string, userIDs ...int) int {
	t.Helper()
	chatID := f.insert(t, "INSERT INTO direct_chats (start_date) VALUES (?)", startDate)
	for _, id := range userIDs {
		f.exec(t, "INSERT INTO direct_chat_users (direct_chat_id, user_id) VALUES (?, ?)", chatID, id)
	}
	return chatID
}

func (f *fixture) addDirectMessage(t *testing.T, chatID, authorID int, dateSend string) {
	t.Helper()
	f.exec(t, `INSERT INTO direct_chat_messages (chat_id, user_id, date_send, ciphertext, iv, key_author, key_receiver)
		VALUES (?, ?, ?, 'c', 'iv', 'ka', 'kr')`, chatID, authorID, dateSend)
}

// localizedFor formats a UTC datetime the way the API does for the given user.
func localizedFor(t *testing.T, f *fixture, userID int, utc string) string {
	t.Helper()
	at, err := time.Parse(time.DateTime, utc)
	if err != nil {
		t.Fatalf("parsing %q: %v", utc, err)
	}
	return Services.LocalizeTimeForUser(at, Services.GetUserLocale(userID, f.db))
}

func getDirectChatList(t *testing.T, f *fixture, userID int) []directChatListEntry {
	t.Helper()
	w := f.do(t, "GET", "/direct-chats", userID, nil)
	expectStatus(t, w, http.StatusOK)
	var list []directChatListEntry
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decoding response: %v (body %s)", err, w.Body.String())
	}
	return list
}

func TestGetDirectChatList_Permissions(t *testing.T) {
	tests := []struct {
		name       string
		user       func(f *fixture) int
		wantStatus int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"guest role", func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"member", func(f *fixture) int { return f.member }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.do(t, "GET", "/direct-chats", tt.user(f), nil)
			if w.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
		})
	}
}

func TestGetDirectChatList_SortedByLatestMessage(t *testing.T) {
	f := newFixture(t)
	alice := f.addUser(t, "alice", roleUser)
	bob := f.addUser(t, "bob", roleUser)
	carol := f.addUser(t, "carol", roleUser)

	withAlice := f.addDirectChat(t, "2026-01-01 10:00:00", f.member, alice)
	f.addDirectMessage(t, withAlice, alice, "2026-03-01 10:00:00")
	withBob := f.addDirectChat(t, "2026-01-02 10:00:00", f.member, bob)
	f.addDirectMessage(t, withBob, bob, "2026-02-01 10:00:00")
	f.addDirectMessage(t, withBob, f.member, "2026-04-01 10:00:00")
	// No messages: placed by its start date, between bob (April) and alice (March).
	withCarol := f.addDirectChat(t, "2026-03-15 10:00:00", f.member, carol)

	list := getDirectChatList(t, f, f.member)

	want := []int{withBob, withCarol, withAlice}
	if len(list) != len(want) {
		t.Fatalf("got %d chats, want %d: %+v", len(list), len(want), list)
	}
	for i, id := range want {
		if list[i].ChatID != id {
			t.Errorf("position %d: chat %d (%s), want chat %d", i, list[i].ChatID, list[i].Username, id)
		}
	}
	if list[0].LastMessageDateLocalized == nil || *list[0].LastMessageDateLocalized == "" {
		t.Errorf("bob's chat has no localized last message date")
	}
	if list[1].LastMessageDateLocalized != nil {
		t.Errorf("carol's chat has no messages but got date %q", *list[1].LastMessageDateLocalized)
	}
}

func TestGetDirectChatList_BlockedChatIgnoresLaterMessages(t *testing.T) {
	f := newFixture(t)
	alice := f.addUser(t, "alice", roleUser)
	bob := f.addUser(t, "bob", roleUser)

	withAlice := f.addDirectChat(t, "2026-01-01 10:00:00", f.member, alice)
	f.addDirectMessage(t, withAlice, alice, "2026-02-01 10:00:00")
	f.addDirectMessage(t, withAlice, alice, "2026-05-01 10:00:00")
	f.exec(t, "UPDATE direct_chat_users SET chat_blocked_since_date = '2026-03-01 10:00:00' WHERE direct_chat_id = ? AND user_id = ?",
		withAlice, f.member)
	withBob := f.addDirectChat(t, "2026-01-01 10:00:00", f.member, bob)
	f.addDirectMessage(t, withBob, bob, "2026-04-01 10:00:00")

	list := getDirectChatList(t, f, f.member)
	if len(list) != 2 || list[0].ChatID != withBob || list[1].ChatID != withAlice {
		t.Fatalf("got %+v, want bob's chat before the blocked chat with alice", list)
	}
	if want := localizedFor(t, f, f.member, "2026-02-01 10:00:00"); list[1].LastMessageDateLocalized == nil || *list[1].LastMessageDateLocalized != want {
		t.Errorf("blocked chat date = %v, want %q (last message before the block)", list[1].LastMessageDateLocalized, want)
	}

	// Alice did not block, so for her the May message counts.
	aliceList := getDirectChatList(t, f, alice)
	if want := localizedFor(t, f, alice, "2026-05-01 10:00:00"); len(aliceList) != 1 || aliceList[0].LastMessageDateLocalized == nil || *aliceList[0].LastMessageDateLocalized != want {
		t.Errorf("alice's list = %+v, want last message date %q", aliceList, want)
	}
}

func TestGetDirectChatList_OnlyOwnChats(t *testing.T) {
	f := newFixture(t)
	alice := f.addUser(t, "alice", roleUser)
	bob := f.addUser(t, "bob", roleUser)
	f.addDirectChat(t, "2026-01-01 10:00:00", alice, bob)
	own := f.addDirectChat(t, "2026-01-01 10:00:00", f.member, alice)

	list := getDirectChatList(t, f, f.member)
	if len(list) != 1 || list[0].ChatID != own || list[0].Username != "alice" {
		t.Errorf("got %+v, want only chat %d with alice", list, own)
	}
}
