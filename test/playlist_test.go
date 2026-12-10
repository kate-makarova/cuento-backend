package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/EventHandlers"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type playlistFixture struct {
	*fixture
	// other and stranger are more ordinary members (role 2), so "someone else's" cases have peers.
	other, stranger int
}

func newPlaylistFixture(t *testing.T) *playlistFixture {
	t.Helper()
	f := &playlistFixture{fixture: newFixture(t)}
	f.other = f.addUser(t, "other", roleUser)
	f.stranger = f.addUser(t, "stranger", roleUser)
	registerNotificationHandlers.Do(EventHandlers.RegisterNotificationEventHandlers)
	// Users are offline in tests; disable push so no background push work outlives the test.
	for _, u := range []int{f.member, f.other, f.admin, f.guestUser} {
		for _, typ := range []string{"playlist_proposal", "playlist_added"} {
			f.exec(t, "INSERT INTO user_notification_setting (user_id, notification_type, disable_push) VALUES (?, ?, TRUE)", u, typ)
		}
	}
	return f
}

func (f *playlistFixture) addPlaylist(t *testing.T, ownerID int, name string) int {
	t.Helper()
	return f.insert(t, "INSERT INTO playlists (name, created_by) VALUES (?, ?)", name, ownerID)
}

func (f *playlistFixture) addTrack(t *testing.T, playlistID, position int, title string) int {
	t.Helper()
	return f.insert(t, "INSERT INTO playlist_entries (playlist_id, title, url, position) VALUES (?, ?, ?, ?)",
		playlistID, title, fmt.Sprintf("https://example.com/%s.mp3", title), position)
}

// addEpisodeIn creates an episode created by authorID in a subforum, played by the given characters.
func (f *playlistFixture) addEpisodeIn(t *testing.T, subforumID, authorID int, name string, characterIDs ...int) int {
	t.Helper()
	topicID := f.addTopic(t, subforumID, authorID, Entities.EpisodeTopic, name)
	episodeID := f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, ?)", topicID, name)
	for _, id := range characterIDs {
		f.exec(t, "INSERT INTO episode_character (episode_id, character_id) VALUES (?, ?)", episodeID, id)
	}
	return episodeID
}

func (f *playlistFixture) attach(t *testing.T, userID, playlistID int, entityType string, entityID int) (int, map[string]interface{}) {
	t.Helper()
	w := f.do(t, "POST", "/association/create", userID, map[string]interface{}{
		"playlist_id": playlistID, "entity_type": entityType, "entity_id": entityID,
	})
	var res map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	return w.Code, res
}

func (f *playlistFixture) associationStatus(t *testing.T, id int) string {
	t.Helper()
	var status string
	if err := f.db.QueryRow("SELECT status FROM playlist_associations WHERE id = ?", id).Scan(&status); err != nil {
		t.Fatalf("loading association %d: %v", id, err)
	}
	return status
}

// waitNotification waits for the async handler to save a notification of a type for a user.
func (f *playlistFixture) waitNotification(t *testing.T, userID int, typ string) Entities.NotificationPlaylist {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var raw string
		err := f.db.QueryRow("SELECT data FROM notifications WHERE user_id = ? AND type = ? ORDER BY id DESC LIMIT 1", userID, typ).Scan(&raw)
		if err == nil {
			var data Entities.NotificationPlaylist
			if err := json.Unmarshal([]byte(raw), &data); err != nil {
				t.Fatalf("decoding notification data: %v", err)
			}
			return data
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s notification for user %d: %v", typ, userID, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// expectNoNotification gives the async handlers a moment, then checks nothing of the type arrived.
func (f *playlistFixture) expectNoNotification(t *testing.T, userID int, typ string) {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	if n := f.count(t, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND type = ?", userID, typ); n != 0 {
		t.Errorf("expected no %s notification for user %d, got %d", typ, userID, n)
	}
}

// entriesBody is a request adding tracks from one source; each row is {title, url}.
func entriesBody(source string, rows ...[2]string) map[string]interface{} {
	entries := make([]map[string]string, len(rows))
	for i, r := range rows {
		entries[i] = map[string]string{"title": r[0], "url": r[1]}
	}
	return map[string]interface{}{"source_site": source, "entries": entries}
}

// lastEntryID is the id of the track inserted last.
func (f *playlistFixture) lastEntryID(t *testing.T) int {
	t.Helper()
	return f.count(t, "SELECT MAX(id) FROM playlist_entries")
}

func idOf(t *testing.T, res map[string]interface{}) int {
	t.Helper()
	id, ok := res["id"].(float64)
	if !ok {
		t.Fatalf("response has no id: %v", res)
	}
	return int(id)
}

func TestCreatePlaylist_Permissions(t *testing.T) {
	tests := []struct {
		name   string
		user   func(f *playlistFixture) int
		body   map[string]interface{}
		status int
	}{
		{"unauthenticated", func(f *playlistFixture) int { return 0 }, map[string]interface{}{"name": "Mix"}, http.StatusUnauthorized},
		{"guest role", func(f *playlistFixture) int { return f.guestUser }, map[string]interface{}{"name": "Mix"}, http.StatusForbidden},
		{"no role", func(f *playlistFixture) int { return f.noRole }, map[string]interface{}{"name": "Mix"}, http.StatusForbidden},
		{"member", func(f *playlistFixture) int { return f.member }, map[string]interface{}{"name": "Mix"}, http.StatusOK},
		{"member with empty name", func(f *playlistFixture) int { return f.member }, map[string]interface{}{"name": "  "}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPlaylistFixture(t)
			w := f.do(t, "POST", "/playlist/create", tt.user(f), tt.body)
			expectStatus(t, w, tt.status)
			want := 0
			if tt.status == http.StatusOK {
				want = 1
			}
			if n := f.count(t, "SELECT COUNT(*) FROM playlists"); n != want {
				t.Errorf("expected %d playlists, got %d", want, n)
			}
		})
	}
}

func TestCreatePlaylist_RoleWithoutCreatePermission(t *testing.T) {
	f := newPlaylistFixture(t)
	f.exec(t, "DELETE FROM role_permission WHERE permission = 'create_playlist' AND role_id = ?", roleUser)
	expectStatus(t, f.do(t, "POST", "/playlist/create", f.member, map[string]interface{}{"name": "Mix"}), http.StatusForbidden)
}

func TestUpdateAndDeletePlaylist_Permissions(t *testing.T) {
	tests := []struct {
		name   string
		user   func(f *playlistFixture) int
		status int
	}{
		{"unauthenticated", func(f *playlistFixture) int { return 0 }, http.StatusUnauthorized},
		{"guest role", func(f *playlistFixture) int { return f.guestUser }, http.StatusForbidden},
		{"another member", func(f *playlistFixture) int { return f.other }, http.StatusForbidden},
		{"owner", func(f *playlistFixture) int { return f.member }, http.StatusOK},
		{"admin (edit_others_playlist)", func(f *playlistFixture) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPlaylistFixture(t)
			id := f.addPlaylist(t, f.member, "Old")
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/update/%d", id), tt.user(f), map[string]interface{}{"name": "New"}), tt.status)
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/delete/%d", id), tt.user(f), nil), tt.status)
			wantLeft := 1
			if tt.status == http.StatusOK {
				wantLeft = 0
			}
			if n := f.count(t, "SELECT COUNT(*) FROM playlists WHERE id = ?", id); n != wantLeft {
				t.Errorf("expected %d playlists left, got %d", wantLeft, n)
			}
		})
	}
}

func TestUpdatePlaylist_Renames(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Old")
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/update/%d", id), f.member, map[string]interface{}{"name": "  New  "}), http.StatusOK)
	var name string
	if err := f.db.QueryRow("SELECT name FROM playlists WHERE id = ?", id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "New" {
		t.Errorf("expected trimmed name New, got %q", name)
	}
	expectStatus(t, f.do(t, "POST", "/playlist/update/999", f.member, map[string]interface{}{"name": "X"}), http.StatusNotFound)
}

func TestDeletePlaylist_RemovesTracksAndAssociations(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Mix")
	f.addTrack(t, id, 1, "a")
	charID, _ := f.addCharacter(t, f.subA, f.member, "Hero")
	f.exec(t, "INSERT INTO playlist_associations (playlist_id, character_id, status, proposed_by) VALUES (?, ?, 'approved', ?)", id, charID, f.member)
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/delete/%d", id), f.member, nil), http.StatusOK)
	if n := f.count(t, "SELECT COUNT(*) FROM playlist_entries") + f.count(t, "SELECT COUNT(*) FROM playlist_associations"); n != 0 {
		t.Errorf("expected tracks and associations to be deleted, %d rows left", n)
	}
}

func TestGetPlaylist(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Mix")
	f.addTrack(t, id, 2, "second")
	f.addTrack(t, id, 1, "first")

	tests := []struct {
		name    string
		user    int
		canEdit bool
	}{
		{"guest", 0, false},
		{"owner", f.member, true},
		{"another member", f.other, false},
		{"admin", f.admin, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", fmt.Sprintf("/playlist/%d", id), tt.user, nil)
			expectStatus(t, w, http.StatusOK)
			var p Entities.Playlist
			decodeBody(t, w, &p)
			if p.Name != "Mix" || p.OwnerName != "member" || p.CanEdit != tt.canEdit {
				t.Errorf("unexpected playlist %+v", p)
			}
			if len(p.Entries) != 2 || *p.Entries[0].Title != "first" || *p.Entries[1].Title != "second" {
				t.Errorf("expected tracks in position order, got %+v", p.Entries)
			}
		})
	}
	expectStatus(t, f.do(t, "GET", "/playlist/999", 0, nil), http.StatusNotFound)
}

func TestPlaylistEntries_AddUpdateDelete(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Mix")

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/%d/entry/create", id), f.member, entriesBody("", [2]string{" ", "https://example.com/a.mp3"})), http.StatusOK)
	entryID := f.lastEntryID(t)
	if n := f.count(t, "SELECT COUNT(*) FROM playlist_entries WHERE id = ? AND title IS NULL AND position = 1", entryID); n != 1 {
		t.Errorf("expected a track at position 1 with no title")
	}

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/%d/entry/create", id), f.member, entriesBody("", [2]string{"", "https://example.com/a.txt"})), http.StatusBadRequest)

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/update/%d", entryID), f.member, map[string]interface{}{"title": "Intro", "url": "https://example.com/b.mp3"}), http.StatusOK)
	var title, url string
	if err := f.db.QueryRow("SELECT title, url FROM playlist_entries WHERE id = ?", entryID).Scan(&title, &url); err != nil {
		t.Fatal(err)
	}
	if title != "Intro" || url != "https://example.com/b.mp3" {
		t.Errorf("track not updated: %q %q", title, url)
	}
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/update/%d", entryID), f.member, map[string]interface{}{"url": "javascript:alert(1)"}), http.StatusBadRequest)

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/delete/%d", entryID), f.member, nil), http.StatusOK)
	if n := f.count(t, "SELECT COUNT(*) FROM playlist_entries"); n != 0 {
		t.Errorf("expected the track to be deleted")
	}
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/delete/%d", entryID), f.member, nil), http.StatusNotFound)
}

func TestPlaylistEntries_Full(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Mix")
	for i := 1; i <= Services.MaxPlaylistEntries; i++ {
		f.addTrack(t, id, i, fmt.Sprintf("t%d", i))
	}
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/%d/entry/create", id), f.member, entriesBody("", [2]string{"", "https://example.com/x.mp3"})), http.StatusBadRequest)
}

func TestPlaylistEntries_AddSeveral(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Mix")
	f.addTrack(t, id, 4, "existing")

	w := f.do(t, "POST", fmt.Sprintf("/playlist/%d/entry/create", id), f.member, entriesBody("SoundCloud",
		[2]string{"One", "https://soundcloud.com/artist/one"},
		[2]string{"", " https://soundcloud.com/artist/two "},
		[2]string{"Three", "https://soundcloud.com/artist/three"}))
	expectStatus(t, w, http.StatusOK)
	var res map[string]interface{}
	decodeBody(t, w, &res)
	if res["added"] != float64(3) {
		t.Errorf("expected added 3, got %v", res)
	}

	rows, err := f.db.Query("SELECT COALESCE(title, ''), url, COALESCE(source_site, ''), position FROM playlist_entries WHERE playlist_id = ? AND position > 4 ORDER BY position", id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var title, url, source string
		var position int
		if err := rows.Scan(&title, &url, &source, &position); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d|%s|%s|%s", position, title, url, source))
	}
	want := []string{
		"5|One|https://soundcloud.com/artist/one|soundcloud",
		"6||https://soundcloud.com/artist/two|soundcloud",
		"7|Three|https://soundcloud.com/artist/three|soundcloud",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("tracks %v, want %v", got, want)
	}
}

// One bad row adds nothing, and the message names the row.
func TestPlaylistEntries_AddSeveral_Rejected(t *testing.T) {
	long := strings.Repeat("x", 256)
	tests := []struct {
		name     string
		prefill  int
		body     map[string]interface{}
		contains string
	}{
		{"bad link in row 2", 0, entriesBody("spotify",
			[2]string{"", "https://open.spotify.com/track/a1"},
			[2]string{"", "https://example.com/a.mp3"}), "Track 2:"},
		{"long title in row 3", 0, entriesBody("",
			[2]string{"", "https://example.com/a.mp3"},
			[2]string{"", "https://example.com/b.mp3"},
			[2]string{long, "https://example.com/c.mp3"}), "Track 3:"},
		{"no rows", 0, entriesBody(""), "at least one link"},
		{"over the cap", Services.MaxPlaylistEntries - 2, entriesBody("",
			[2]string{"", "https://example.com/a.mp3"},
			[2]string{"", "https://example.com/b.mp3"},
			[2]string{"", "https://example.com/c.mp3"}), "at most 100"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPlaylistFixture(t)
			id := f.addPlaylist(t, f.member, "Mix")
			for i := 1; i <= tt.prefill; i++ {
				f.addTrack(t, id, i, fmt.Sprintf("t%d", i))
			}
			w := f.do(t, "POST", fmt.Sprintf("/playlist/%d/entry/create", id), f.member, tt.body)
			expectStatus(t, w, http.StatusBadRequest)
			var res map[string]string
			decodeBody(t, w, &res)
			if !strings.Contains(res["error"], tt.contains) {
				t.Errorf("error %q should contain %q", res["error"], tt.contains)
			}
			if n := f.count(t, "SELECT COUNT(*) FROM playlist_entries WHERE playlist_id = ?", id); n != tt.prefill {
				t.Errorf("expected nothing added, have %d tracks", n)
			}
		})
	}
}

func TestPlaylistEntries_Move(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Mix")
	a := f.addTrack(t, id, 1, "a")
	b := f.addTrack(t, id, 2, "b")
	c := f.addTrack(t, id, 5, "c")

	order := func() string {
		rows, err := f.db.Query("SELECT title FROM playlist_entries WHERE playlist_id = ? ORDER BY position", id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		s := ""
		for rows.Next() {
			var title string
			if err := rows.Scan(&title); err != nil {
				t.Fatal(err)
			}
			s += title
		}
		return s
	}
	steps := []struct {
		entry     int
		direction string
		status    int
		want      string
	}{
		{c, "up", http.StatusOK, "acb"},
		{a, "down", http.StatusOK, "cab"},
		{c, "up", http.StatusOK, "cab"},   // first track: nothing changes
		{b, "down", http.StatusOK, "cab"}, // last track: nothing changes
		{b, "sideways", http.StatusBadRequest, "cab"},
	}
	for _, s := range steps {
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/move/%d", s.entry), f.member, map[string]interface{}{"direction": s.direction}), s.status)
		if got := order(); got != s.want {
			t.Errorf("after moving %d %s: order %q, want %q", s.entry, s.direction, got, s.want)
		}
	}
}

func TestPlaylistEntries_Permissions(t *testing.T) {
	tests := []struct {
		name   string
		user   func(f *playlistFixture) int
		status int
	}{
		{"unauthenticated", func(f *playlistFixture) int { return 0 }, http.StatusUnauthorized},
		{"guest role", func(f *playlistFixture) int { return f.guestUser }, http.StatusForbidden},
		{"another member", func(f *playlistFixture) int { return f.other }, http.StatusForbidden},
		{"admin", func(f *playlistFixture) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPlaylistFixture(t)
			id := f.addPlaylist(t, f.member, "Mix")
			entry := f.addTrack(t, id, 1, "a")
			f.addTrack(t, id, 2, "b")
			user := tt.user(f)
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/%d/entry/create", id), user, entriesBody("", [2]string{"", "https://example.com/c.mp3"})), tt.status)
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/update/%d", entry), user, map[string]interface{}{"url": "https://example.com/d.mp3"}), tt.status)
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/move/%d", entry), user, map[string]interface{}{"direction": "down"}), tt.status)
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/delete/%d", entry), user, nil), tt.status)
		})
	}
}

func TestListMyPlaylists(t *testing.T) {
	f := newPlaylistFixture(t)
	mine := f.addPlaylist(t, f.member, "B side")
	f.addPlaylist(t, f.member, "A side")
	f.addPlaylist(t, f.other, "Not mine")
	f.addTrack(t, mine, 1, "a")
	f.addTrack(t, mine, 2, "b")
	hero, _ := f.addCharacter(t, f.subA, f.other, "Hero")
	villain, _ := f.addCharacter(t, f.subA, f.other, "Villain")
	f.exec(t, "INSERT INTO playlist_associations (playlist_id, character_id, status, proposed_by) VALUES (?, ?, 'pending', ?)", mine, hero, f.member)
	f.exec(t, "INSERT INTO playlist_associations (playlist_id, character_id, status, proposed_by) VALUES (?, ?, 'declined', ?)", mine, villain, f.member)

	expectStatus(t, f.do(t, "GET", "/playlists/mine", 0, nil), http.StatusUnauthorized)
	expectStatus(t, f.do(t, "GET", "/playlists/mine", f.guestUser, nil), http.StatusForbidden)

	w := f.do(t, "GET", "/playlists/mine", f.member, nil)
	expectStatus(t, w, http.StatusOK)
	var res struct {
		Playlists []Entities.MyPlaylist `json:"playlists"`
		HasMore   bool                  `json:"has_more"`
	}
	decodeBody(t, w, &res)
	if len(res.Playlists) != 2 || res.Playlists[0].Name != "A side" || res.Playlists[1].Name != "B side" || res.HasMore {
		t.Fatalf("expected own playlists by name, got %+v", res)
	}
	b := res.Playlists[1]
	if b.EntryCount != 2 || len(b.Associations) != 2 {
		t.Fatalf("expected 2 tracks and 2 associations, got %+v", b)
	}
	pending, declined := b.Associations[0], b.Associations[1]
	if pending.EntityName != "Hero" || pending.EntityType != "character" || pending.Status != "pending" || !pending.CanRemove {
		t.Errorf("unexpected pending association %+v", pending)
	}
	if declined.Status != "declined" || declined.CanRemove {
		t.Errorf("a declined association must not be removable by the playlist side: %+v", declined)
	}
}

func TestAttachPlaylist_Approval(t *testing.T) {
	t.Run("character owner attaches: approved, nobody notified", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		hero, _ := f.addCharacter(t, f.subA, f.member, "Hero")
		code, res := f.attach(t, f.member, p, "character", hero)
		if code != http.StatusOK || res["status"] != "approved" {
			t.Fatalf("expected approved, got %d %v", code, res)
		}
		f.expectNoNotification(t, f.member, "playlist_proposal")
	})

	t.Run("someone else's character: pending, owner notified", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		hero, _ := f.addCharacter(t, f.subA, f.other, "Hero")
		code, res := f.attach(t, f.member, p, "character", hero)
		if code != http.StatusOK || res["status"] != "pending" {
			t.Fatalf("expected pending, got %d %v", code, res)
		}
		data := f.waitNotification(t, f.other, "playlist_proposal")
		if data.PlaylistId != p || data.EntityType != "character" || data.EntityId != hero || data.EntityName != "Hero" || data.UserName != "member" {
			t.Errorf("unexpected notification data %+v", data)
		}
	})

	t.Run("someone else's wanted character: pending, author notified", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		wanted, topic := f.addWantedCharacter(t, f.subA, f.other, "Lost sister", Entities.ActiveWantedCharacter)
		code, res := f.attach(t, f.member, p, "wanted_character", wanted)
		if code != http.StatusOK || res["status"] != "pending" {
			t.Fatalf("expected pending, got %d %v", code, res)
		}
		data := f.waitNotification(t, f.other, "playlist_proposal")
		if data.TopicId == nil || *data.TopicId != topic {
			t.Errorf("expected the wanted character's topic in the notification, got %+v", data)
		}
	})

	t.Run("wanted character author attaches: approved", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		wanted, _ := f.addWantedCharacter(t, f.subA, f.member, "Lost sister", Entities.ActiveWantedCharacter)
		if _, res := f.attach(t, f.member, p, "wanted_character", wanted); res["status"] != "approved" {
			t.Fatalf("expected approved, got %v", res)
		}
	})

	t.Run("episode player: approved, other players notified", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		mine, _ := f.addCharacter(t, f.subA, f.member, "Mine")
		theirs, _ := f.addCharacter(t, f.subA, f.other, "Theirs")
		episode := f.addEpisodeIn(t, f.subA, f.admin, "Duel", mine, theirs)
		if _, res := f.attach(t, f.member, p, "episode", episode); res["status"] != "approved" {
			t.Fatalf("expected approved, got %v", res)
		}
		data := f.waitNotification(t, f.other, "playlist_added")
		if data.EntityType != "episode" || data.EntityName != "Duel" {
			t.Errorf("unexpected notification data %+v", data)
		}
		f.expectNoNotification(t, f.member, "playlist_added")
		f.expectNoNotification(t, f.admin, "playlist_proposal")
	})

	t.Run("not a player: pending, episode creator notified", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		theirs, _ := f.addCharacter(t, f.subA, f.other, "Theirs")
		episode := f.addEpisodeIn(t, f.subA, f.admin, "Duel", theirs)
		if _, res := f.attach(t, f.member, p, "episode", episode); res["status"] != "pending" {
			t.Fatalf("expected pending, got %v", res)
		}
		f.waitNotification(t, f.admin, "playlist_proposal")
		f.expectNoNotification(t, f.other, "playlist_added")
	})

	t.Run("episode creator who does not play: approved, players notified", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.admin, "Mix")
		theirs, _ := f.addCharacter(t, f.subA, f.other, "Theirs")
		episode := f.addEpisodeIn(t, f.subA, f.admin, "Duel", theirs)
		if _, res := f.attach(t, f.admin, p, "episode", episode); res["status"] != "approved" {
			t.Fatalf("expected approved, got %v", res)
		}
		f.waitNotification(t, f.other, "playlist_added")
	})

	t.Run("character without a player: nobody can approve", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		hero, _ := f.addCharacter(t, f.subA, f.other, "Hero")
		f.exec(t, "UPDATE character_base SET user_id = NULL WHERE id = ?", hero)
		code, _ := f.attach(t, f.member, p, "character", hero)
		if code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", code)
		}
	})

	t.Run("duplicate and declined proposals are refused", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		hero, _ := f.addCharacter(t, f.subA, f.other, "Hero")
		_, res := f.attach(t, f.member, p, "character", hero)
		if code, _ := f.attach(t, f.member, p, "character", hero); code != http.StatusConflict {
			t.Errorf("expected 409 for a duplicate, got %d", code)
		}
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/association/decline/%d", idOf(t, res)), f.other, nil), http.StatusOK)
		if code, _ := f.attach(t, f.member, p, "character", hero); code != http.StatusConflict {
			t.Errorf("expected 409 after a decline, got %d", code)
		}
	})

	t.Run("bad targets", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		if code, _ := f.attach(t, f.member, p, "faction", 1); code != http.StatusBadRequest {
			t.Errorf("expected 400 for an unknown type, got %d", code)
		}
		if code, _ := f.attach(t, f.member, p, "character", 999); code != http.StatusNotFound {
			t.Errorf("expected 404 for a missing character, got %d", code)
		}
		hero, topic := f.addCharacter(t, f.subA, f.other, "Hero")
		f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, topic)
		if code, _ := f.attach(t, f.member, p, "character", hero); code != http.StatusNotFound {
			t.Errorf("expected 404 for a character whose topic is deleted, got %d", code)
		}
	})
}

// Attaching touches subforum topics, so both permission layers are exercised: the endpoint role
// and subforum_read of the target's subforum.
func TestAttachPlaylist_Permissions(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(t *testing.T, f *playlistFixture) (userID, playlistID int)
		target func(t *testing.T, f *playlistFixture) int // a character in some subforum
		status int
	}{
		{"unauthenticated",
			func(t *testing.T, f *playlistFixture) (int, int) { return 0, f.addPlaylist(t, f.member, "Mix") },
			func(t *testing.T, f *playlistFixture) int { c, _ := f.addCharacter(t, f.subA, f.other, "C"); return c },
			http.StatusUnauthorized},
		{"subforum permission but insufficient role (guest role)",
			func(t *testing.T, f *playlistFixture) (int, int) {
				return f.guestUser, f.addPlaylist(t, f.guestUser, "Mix")
			},
			func(t *testing.T, f *playlistFixture) int { c, _ := f.addCharacter(t, f.subA, f.other, "C"); return c },
			http.StatusForbidden},
		{"role ok but no subforum permission (subB)",
			func(t *testing.T, f *playlistFixture) (int, int) { return f.member, f.addPlaylist(t, f.member, "Mix") },
			func(t *testing.T, f *playlistFixture) int { c, _ := f.addCharacter(t, f.subB, f.admin, "C"); return c },
			http.StatusForbidden},
		{"private subforum the user is not listed in",
			func(t *testing.T, f *playlistFixture) (int, int) { return f.member, f.addPlaylist(t, f.member, "Mix") },
			func(t *testing.T, f *playlistFixture) int {
				c, _ := f.addCharacter(t, f.subPrivate, f.other, "C")
				return c
			},
			http.StatusForbidden},
		{"role and subforum permission",
			func(t *testing.T, f *playlistFixture) (int, int) { return f.member, f.addPlaylist(t, f.member, "Mix") },
			func(t *testing.T, f *playlistFixture) int { c, _ := f.addCharacter(t, f.subA, f.other, "C"); return c },
			http.StatusOK},
		{"admin with permission for subB",
			func(t *testing.T, f *playlistFixture) (int, int) { return f.admin, f.addPlaylist(t, f.admin, "Mix") },
			func(t *testing.T, f *playlistFixture) int { c, _ := f.addCharacter(t, f.subB, f.other, "C"); return c },
			http.StatusOK},
		{"someone else's playlist",
			func(t *testing.T, f *playlistFixture) (int, int) { return f.member, f.addPlaylist(t, f.other, "Mix") },
			func(t *testing.T, f *playlistFixture) int { c, _ := f.addCharacter(t, f.subA, f.member, "C"); return c },
			http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPlaylistFixture(t)
			userID, playlistID := tt.setup(t, f)
			code, res := f.attach(t, userID, playlistID, "character", tt.target(t, f))
			if code != tt.status {
				t.Errorf("expected %d, got %d (%v)", tt.status, code, res)
			}
		})
	}
}

func TestReviewAssociation(t *testing.T) {
	// propose makes member propose a playlist for other's character in subforum.
	propose := func(t *testing.T, f *playlistFixture, subforum int) int {
		p := f.addPlaylist(t, f.member, "Mix")
		hero, _ := f.addCharacter(t, subforum, f.other, "Hero")
		return f.insert(t, "INSERT INTO playlist_associations (playlist_id, character_id, status, proposed_by) VALUES (?, ?, 'pending', ?)", p, hero, f.member)
	}

	for _, action := range []string{"approve", "decline"} {
		t.Run(action+" permissions", func(t *testing.T) {
			tests := []struct {
				name     string
				user     func(f *playlistFixture) int
				subforum func(f *playlistFixture) int
				status   int
			}{
				{"unauthenticated", func(f *playlistFixture) int { return 0 }, func(f *playlistFixture) int { return f.subA }, http.StatusUnauthorized},
				{"guest role", func(f *playlistFixture) int { return f.guestUser }, func(f *playlistFixture) int { return f.subA }, http.StatusForbidden},
				{"the proposer", func(f *playlistFixture) int { return f.member }, func(f *playlistFixture) int { return f.subA }, http.StatusForbidden},
				{"admin who is not the owner", func(f *playlistFixture) int { return f.admin }, func(f *playlistFixture) int { return f.subA }, http.StatusForbidden},
				{"owner without access to the subforum", func(f *playlistFixture) int { return f.other }, func(f *playlistFixture) int { return f.subB }, http.StatusForbidden},
				{"owner", func(f *playlistFixture) int { return f.other }, func(f *playlistFixture) int { return f.subA }, http.StatusOK},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					f := newPlaylistFixture(t)
					id := propose(t, f, tt.subforum(f))
					expectStatus(t, f.do(t, "POST", fmt.Sprintf("/association/%s/%d", action, id), tt.user(f), nil), tt.status)
					want := "pending"
					if tt.status == http.StatusOK {
						want = map[string]string{"approve": "approved", "decline": "declined"}[action]
					}
					if got := f.associationStatus(t, id); got != want {
						t.Errorf("expected status %s, got %s", want, got)
					}
				})
			}
		})
	}

	t.Run("only pending associations can be reviewed", func(t *testing.T) {
		f := newPlaylistFixture(t)
		id := propose(t, f, f.subA)
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/association/approve/%d", id), f.other, nil), http.StatusOK)
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/association/decline/%d", id), f.other, nil), http.StatusConflict)
		expectStatus(t, f.do(t, "POST", "/association/approve/999", f.other, nil), http.StatusNotFound)
	})

	t.Run("approving an episode proposal notifies its players", func(t *testing.T) {
		f := newPlaylistFixture(t)
		p := f.addPlaylist(t, f.member, "Mix")
		theirs, _ := f.addCharacter(t, f.subA, f.other, "Theirs")
		episode := f.addEpisodeIn(t, f.subA, f.admin, "Duel", theirs)
		_, res := f.attach(t, f.member, p, "episode", episode)
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/association/approve/%d", idOf(t, res)), f.admin, nil), http.StatusOK)
		data := f.waitNotification(t, f.other, "playlist_added")
		if data.UserName != "admin" {
			t.Errorf("expected the approver as the one who added it, got %+v", data)
		}
	})
}

func TestRemoveAssociation(t *testing.T) {
	tests := []struct {
		name   string
		status string
		user   func(f *playlistFixture) int
		code   int
	}{
		{"unauthenticated", "approved", func(f *playlistFixture) int { return 0 }, http.StatusUnauthorized},
		{"guest role", "approved", func(f *playlistFixture) int { return f.guestUser }, http.StatusForbidden},
		{"unrelated member", "approved", func(f *playlistFixture) int { return f.stranger }, http.StatusForbidden},
		{"playlist owner, approved", "approved", func(f *playlistFixture) int { return f.member }, http.StatusOK},
		{"playlist owner, pending", "pending", func(f *playlistFixture) int { return f.member }, http.StatusOK},
		{"playlist owner, declined", "declined", func(f *playlistFixture) int { return f.member }, http.StatusForbidden},
		{"target owner, approved", "approved", func(f *playlistFixture) int { return f.other }, http.StatusOK},
		{"target owner, declined", "declined", func(f *playlistFixture) int { return f.other }, http.StatusOK},
		{"admin (edit_others_playlist)", "approved", func(f *playlistFixture) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPlaylistFixture(t)
			p := f.addPlaylist(t, f.member, "Mix")
			hero, _ := f.addCharacter(t, f.subA, f.other, "Hero")
			id := f.insert(t, "INSERT INTO playlist_associations (playlist_id, character_id, status, proposed_by) VALUES (?, ?, ?, ?)", p, hero, tt.status, f.member)
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/association/delete/%d", id), tt.user(f), nil), tt.code)
			want := 1
			if tt.code == http.StatusOK {
				want = 0
			}
			if n := f.count(t, "SELECT COUNT(*) FROM playlist_associations WHERE id = ?", id); n != want {
				t.Errorf("expected %d associations left, got %d", want, n)
			}
		})
	}
}

func TestGetTargetAssociations(t *testing.T) {
	type response struct {
		Approved  []Entities.PlaylistAssociation `json:"approved"`
		Pending   []Entities.PlaylistAssociation `json:"pending"`
		CanAttach bool                           `json:"can_attach"`
	}
	setup := func(t *testing.T) (*playlistFixture, int) {
		f := newPlaylistFixture(t)
		approved := f.addPlaylist(t, f.member, "Approved mix")
		pending := f.addPlaylist(t, f.member, "Pending mix")
		declined := f.addPlaylist(t, f.member, "Declined mix")
		hero, _ := f.addCharacter(t, f.subA, f.other, "Hero")
		for _, row := range []struct {
			playlist int
			status   string
		}{{approved, "approved"}, {pending, "pending"}, {declined, "declined"}} {
			f.exec(t, "INSERT INTO playlist_associations (playlist_id, character_id, status, proposed_by) VALUES (?, ?, ?, ?)", row.playlist, hero, row.status, f.member)
		}
		return f, hero
	}
	get := func(t *testing.T, f *playlistFixture, userID int, path string) response {
		w := f.do(t, "GET", path, userID, nil)
		expectStatus(t, w, http.StatusOK)
		var res response
		decodeBody(t, w, &res)
		return res
	}

	t.Run("who sees what", func(t *testing.T) {
		f, hero := setup(t)
		path := fmt.Sprintf("/associations/character/%d", hero)
		tests := []struct {
			name                    string
			user                    int
			approved, pending       int
			canAttach, canRemoveAny bool
		}{
			{"guest", 0, 1, 0, false, false},
			{"proposer", f.member, 1, 0, true, true},
			{"target owner", f.other, 1, 1, true, true},
			{"admin", f.admin, 1, 0, true, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				res := get(t, f, tt.user, path)
				if len(res.Approved) != tt.approved || len(res.Pending) != tt.pending || res.CanAttach != tt.canAttach {
					t.Fatalf("got %d approved, %d pending, can_attach %v", len(res.Approved), len(res.Pending), res.CanAttach)
				}
				if res.Approved[0].PlaylistName != "Approved mix" || res.Approved[0].CanRemove != tt.canRemoveAny {
					t.Errorf("unexpected approved association %+v", res.Approved[0])
				}
				if tt.pending > 0 && (res.Pending[0].PlaylistName != "Pending mix" || res.Pending[0].ProposedBy == nil || *res.Pending[0].ProposedBy != "member") {
					t.Errorf("unexpected pending association %+v", res.Pending[0])
				}
			})
		}
	})

	t.Run("without see_associations approved playlists are hidden", func(t *testing.T) {
		f, hero := setup(t)
		f.exec(t, "DELETE FROM role_permission WHERE permission = 'see_associations'")
		path := fmt.Sprintf("/associations/character/%d", hero)
		if res := get(t, f, f.member, path); len(res.Approved) != 0 {
			t.Errorf("expected no approved playlists, got %d", len(res.Approved))
		}
		if res := get(t, f, f.other, path); len(res.Approved) != 0 || len(res.Pending) != 1 {
			t.Errorf("the owner still sees proposals only, got %d approved, %d pending", len(res.Approved), len(res.Pending))
		}
	})

	t.Run("subforum access", func(t *testing.T) {
		f := newPlaylistFixture(t)
		hidden, _ := f.addCharacter(t, f.subB, f.admin, "Hidden")
		path := fmt.Sprintf("/associations/character/%d", hidden)
		expectStatus(t, f.do(t, "GET", path, f.member, nil), http.StatusNotFound)
		expectStatus(t, f.do(t, "GET", path, 0, nil), http.StatusNotFound)
		expectStatus(t, f.do(t, "GET", path, f.admin, nil), http.StatusOK)
		expectStatus(t, f.do(t, "GET", "/associations/faction/1", f.admin, nil), http.StatusBadRequest)
	})
}

// Removing an association touches a subforum topic: without read access to the target's
// subforum even the playlist's owner may not remove it.
func TestRemoveAssociation_SubforumAccess(t *testing.T) {
	f := newPlaylistFixture(t)
	p := f.addPlaylist(t, f.member, "Mix")
	hidden, _ := f.addCharacter(t, f.subB, f.admin, "Hidden")
	id := f.insert(t, "INSERT INTO playlist_associations (playlist_id, character_id, status, proposed_by) VALUES (?, ?, 'approved', ?)", p, hidden, f.member)
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/association/delete/%d", id), f.member, nil), http.StatusForbidden)
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/association/delete/%d", id), f.admin, nil), http.StatusOK)
}

// Tracks take the same links a post's [audio] tag does, and the playlist shows the same player.
func TestPlaylistEntries_StreamingServices(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Mix")
	create := func(body map[string]interface{}) int {
		t.Helper()
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/%d/entry/create", id), f.member, body), http.StatusOK)
		return f.lastEntryID(t)
	}
	direct := create(entriesBody("", [2]string{"Intro", "https://example.com/intro.ogg"}))
	cloud := create(entriesBody("SoundCloud", [2]string{"", "https://soundcloud.com/artist/track"}))

	if n := f.count(t, "SELECT COUNT(*) FROM playlist_entries WHERE id = ? AND source_site IS NULL", direct); n != 1 {
		t.Errorf("a direct file must have no source_site")
	}
	if n := f.count(t, "SELECT COUNT(*) FROM playlist_entries WHERE id = ? AND source_site = 'soundcloud'", cloud); n != 1 {
		t.Errorf("expected source_site stored lower-case")
	}

	for _, body := range []map[string]interface{}{
		entriesBody("soundcloud", [2]string{"", "https://example.com/a.mp3"}),
		entriesBody("", [2]string{"", "https://soundcloud.com/artist/track"}),
		entriesBody("napster", [2]string{"", "https://soundcloud.com/artist/track"}),
	} {
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist/%d/entry/create", id), f.member, body), http.StatusBadRequest)
	}

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/playlist-entry/update/%d", direct), f.member,
		map[string]interface{}{"title": "Intro", "url": "https://open.spotify.com/track/abc123", "source_site": "spotify"}), http.StatusOK)

	w := f.do(t, "GET", fmt.Sprintf("/playlist/%d", id), 0, nil)
	expectStatus(t, w, http.StatusOK)
	var p Entities.Playlist
	decodeBody(t, w, &p)
	if len(p.Entries) != 2 {
		t.Fatalf("expected 2 tracks, got %+v", p.Entries)
	}
	spotify, soundcloud := p.Entries[0], p.Entries[1]
	if spotify.SourceSite == nil || *spotify.SourceSite != "spotify" || !strings.Contains(spotify.PlayerHtml, `src="https://open.spotify.com/embed/track/abc123"`) {
		t.Errorf("unexpected spotify track %+v", spotify)
	}
	if !strings.Contains(soundcloud.PlayerHtml, "<iframe ") || !strings.Contains(soundcloud.PlayerHtml, "w.soundcloud.com/player") {
		t.Errorf("expected a SoundCloud embed, got %s", soundcloud.PlayerHtml)
	}
}

func TestGetPlaylist_DirectFilePlayer(t *testing.T) {
	f := newPlaylistFixture(t)
	id := f.addPlaylist(t, f.member, "Mix")
	f.addTrack(t, id, 1, "theme")
	w := f.do(t, "GET", fmt.Sprintf("/playlist/%d", id), 0, nil)
	expectStatus(t, w, http.StatusOK)
	var p Entities.Playlist
	decodeBody(t, w, &p)
	if got := p.Entries[0].PlayerHtml; !strings.Contains(got, "<audio ") || !strings.Contains(got, `src="https://example.com/theme.mp3"`) {
		t.Errorf("expected an audio element, got %s", got)
	}
}
