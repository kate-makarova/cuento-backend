package test

import (
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type dashboardEpisodePage struct {
	Episodes []Entities.DashboardEpisode `json:"episodes"`
	HasMore  bool                        `json:"has_more"`
}

// addDashboardEpisode creates a scene with the given status in a subforum, created daysAgo days ago.
func (f *fixture) addDashboardEpisode(t *testing.T, subforumID int, name string, status Entities.EpisodeStatus, daysAgo int, characterIDs ...int) (episodeID, topicID int) {
	t.Helper()
	topicID = f.addTopic(t, subforumID, f.admin, Entities.EpisodeTopic, name)
	f.exec(t, "UPDATE topics SET date_created = NOW() - INTERVAL ? DAY, date_last_post = NOW() - INTERVAL ? DAY WHERE id = ?", daysAgo, daysAgo, topicID)
	episodeID = f.insert(t, "INSERT INTO episode_base (topic_id, name, episode_status) VALUES (?, ?, ?)", topicID, name, status)
	for _, characterID := range characterIDs {
		f.exec(t, "INSERT INTO episode_character (episode_id, character_id) VALUES (?, ?)", episodeID, characterID)
	}
	return episodeID, topicID
}

func decodeJSON(t *testing.T, body []byte, v interface{}) {
	t.Helper()
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}
}

func episodeNames(items []Entities.DashboardEpisode) string {
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.Name
	}
	return strings.Join(names, ",")
}

func TestLogin_RecordsPreviousLogin(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "UPDATE users SET date_last_visit = '2026-01-02 03:04:05' WHERE id = ?", f.member)

	w := f.do(t, "POST", "/login", 0, Controllers.Credentials{Username: "member", Password: fixturePassword})
	expectStatus(t, w, http.StatusOK)

	if n := f.count(t, "SELECT COUNT(*) FROM users WHERE id = ? AND date_previous_login = '2026-01-02 03:04:05'", f.member); n != 1 {
		t.Errorf("date_previous_login was not set to the last visit before login")
	}
}

func TestGetDashboardTabs_ActiveCharactersAndMasksInActiveScenes(t *testing.T) {
	f := newFixture(t)
	alpha, _ := f.addCharacter(t, f.subA, f.member, "Alpha")
	gone, _ := f.addCharacter(t, f.subA, f.member, "Gone")
	f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.InactiveCharacter, gone)
	f.addCharacter(t, f.subA, f.admin, "Someone else's")

	playing := f.addMask(t, f.member, "Masked")
	finishedOnly := f.addMask(t, f.member, "Retired mask")
	archived := f.addMask(t, f.member, "Archived mask")
	f.exec(t, "UPDATE character_profile_base SET is_archived = 1 WHERE id = ?", archived)
	active, _ := f.addDashboardEpisode(t, f.subA, "Live", Entities.ActiveEpisode, 1, alpha)
	finished, _ := f.addDashboardEpisode(t, f.subA, "Done", Entities.FinishedEpisode, 1)
	f.exec(t, "INSERT INTO episode_mask (episode_id, mask_id) VALUES (?, ?), (?, ?), (?, ?)",
		active, playing, finished, finishedOnly, active, archived)

	w := f.do(t, "GET", "/user-dashboard/tabs", f.member, nil)
	expectStatus(t, w, http.StatusOK)
	var tabs []Entities.DashboardTab
	decodeJSON(t, w.Body.Bytes(), &tabs)

	got := make([]string, len(tabs))
	for i, tab := range tabs {
		got[i] = string(tab.Kind) + ":" + tab.Name
	}
	if want := "character:Alpha,mask:Masked"; strings.Join(got, ",") != want {
		t.Errorf("tabs = %q, want %q", strings.Join(got, ","), want)
	}
}

func TestGetDashboardEpisodes_Groups(t *testing.T) {
	f := newFixture(t)
	alpha, _ := f.addCharacter(t, f.subA, f.member, "Alpha")
	f.addDashboardEpisode(t, f.subA, "Older active", Entities.ActiveEpisode, 3, alpha)
	f.addDashboardEpisode(t, f.subA, "Newer active", Entities.ActiveEpisode, 1, alpha)
	f.addDashboardEpisode(t, f.subA, "Finished", Entities.FinishedEpisode, 1, alpha)
	f.addDashboardEpisode(t, f.subA, "Inactive", Entities.InactiveEpisode, 1, alpha)
	f.addDashboardEpisode(t, f.subA, "Not mine", Entities.ActiveEpisode, 1)
	_, deletedTopic := f.addDashboardEpisode(t, f.subA, "Deleted", Entities.ActiveEpisode, 1, alpha)
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deletedTopic)
	f.addDashboardEpisode(t, f.subB, "Unreadable", Entities.ActiveEpisode, 1, alpha)

	tests := []struct {
		group string
		want  string
	}{
		{"active", "Newer active,Older active"},
		{"finished", "Finished"},
		{"inactive", "Inactive"},
	}
	for _, tt := range tests {
		t.Run(tt.group, func(t *testing.T) {
			w := f.do(t, "GET", fmt.Sprintf("/user-dashboard/episodes/character/%d/%s", alpha, tt.group), f.member, nil)
			expectStatus(t, w, http.StatusOK)
			var page dashboardEpisodePage
			decodeJSON(t, w.Body.Bytes(), &page)
			if got := episodeNames(page.Episodes); got != tt.want {
				t.Errorf("episodes = %q, want %q", got, tt.want)
			}
			for _, e := range page.Episodes {
				if e.DateLastPostLocalized == nil || *e.DateLastPostLocalized == "" {
					t.Errorf("episode %q has no localized date", e.Name)
				}
			}
		})
	}
}

func TestGetDashboardEpisodes_Mask(t *testing.T) {
	f := newFixture(t)
	mask := f.addMask(t, f.member, "Masked")
	withMask, _ := f.addDashboardEpisode(t, f.subA, "Masked scene", Entities.ActiveEpisode, 1)
	f.addDashboardEpisode(t, f.subA, "Other scene", Entities.ActiveEpisode, 1)
	f.exec(t, "INSERT INTO episode_mask (episode_id, mask_id) VALUES (?, ?)", withMask, mask)

	w := f.do(t, "GET", fmt.Sprintf("/user-dashboard/episodes/mask/%d/active", mask), f.member, nil)
	expectStatus(t, w, http.StatusOK)
	var page dashboardEpisodePage
	decodeJSON(t, w.Body.Bytes(), &page)
	if got := episodeNames(page.Episodes); got != "Masked scene" {
		t.Errorf("episodes = %q, want %q", got, "Masked scene")
	}
}

func TestGetDashboardEpisodes_NotViewed(t *testing.T) {
	f := newFixture(t)
	alpha, _ := f.addCharacter(t, f.subA, f.member, "Alpha")
	_, readTopic := f.addDashboardEpisode(t, f.subA, "Read", Entities.ActiveEpisode, 2, alpha)
	_, unreadTopic := f.addDashboardEpisode(t, f.subA, "Unread", Entities.ActiveEpisode, 1, alpha)
	readPost := f.addPost(t, readTopic, f.admin, "seen")
	seenPost := f.addPost(t, unreadTopic, f.admin, "seen")
	f.addPost(t, unreadTopic, f.admin, "new")
	f.exec(t, "INSERT INTO user_topic_view (user_id, topic_id, post_id) VALUES (?, ?, ?), (?, ?, ?)",
		f.member, readTopic, readPost, f.member, unreadTopic, seenPost)

	w := f.do(t, "GET", fmt.Sprintf("/user-dashboard/episodes/character/%d/active", alpha), f.member, nil)
	expectStatus(t, w, http.StatusOK)
	var page dashboardEpisodePage
	decodeJSON(t, w.Body.Bytes(), &page)
	got := map[string]bool{}
	for _, e := range page.Episodes {
		got[e.Name] = e.NotViewed
	}
	if got["Read"] || !got["Unread"] {
		t.Errorf("not_viewed = %v, want Read=false Unread=true", got)
	}
}

func TestGetDashboardFactions(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "UPDATE users SET date_previous_login = NOW() - INTERVAL 2 DAY WHERE id = ?", f.member)
	house := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('House', 0, true, ?)", Entities.FactionActive)
	hidden := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('Hidden', 0, true, ?)", Entities.FactionPending)
	alpha, _ := f.addCharacter(t, f.subA, f.member, "Alpha")
	ally, _ := f.addCharacter(t, f.subA, f.admin, "Ally")
	outsider, _ := f.addCharacter(t, f.subA, f.admin, "Outsider")
	f.exec(t, "INSERT INTO character_faction (character_id, faction_id) VALUES (?, ?), (?, ?), (?, ?)", alpha, house, ally, house, alpha, hidden)

	f.addDashboardEpisode(t, f.subA, "Ally's new scene", Entities.ActiveEpisode, 1, ally)
	f.addDashboardEpisode(t, f.subA, "Ally's old scene", Entities.ActiveEpisode, 5, ally)
	f.addDashboardEpisode(t, f.subA, "Outsider's new scene", Entities.ActiveEpisode, 1, outsider)
	f.addDashboardEpisode(t, f.subB, "Unreadable new scene", Entities.ActiveEpisode, 1, ally)

	rules := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Rules")
	f.addPost(t, rules, f.admin, "first")
	secret := f.addTopic(t, f.subB, f.admin, Entities.LoreTopic, "Secret lore")
	deleted := f.addTopic(t, f.subA, f.admin, Entities.LoreTopic, "Deleted lore")
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deleted)
	f.exec(t, "INSERT INTO faction_topics (faction_id, topic_id) VALUES (?, ?), (?, ?), (?, ?)", house, rules, house, secret, house, deleted)

	w := f.do(t, "GET", fmt.Sprintf("/user-dashboard/factions/%d", alpha), f.member, nil)
	expectStatus(t, w, http.StatusOK)
	var factions []Entities.DashboardFaction
	decodeJSON(t, w.Body.Bytes(), &factions)

	if len(factions) != 1 || factions[0].Name != "House" {
		t.Fatalf("factions = %+v, want only House", factions)
	}
	if got := episodeNames(factions[0].NewEpisodes); got != "Ally's new scene" {
		t.Errorf("new episodes = %q, want %q", got, "Ally's new scene")
	}
	topics := factions[0].Topics
	if len(topics) != 1 || topics[0].Name != "Rules" || !topics[0].NotViewed {
		t.Errorf("topics = %+v, want unread Rules only", topics)
	}
}

func TestDashboardEndpoints_Access(t *testing.T) {
	endpoints := map[string]func(character int) string{
		"tabs":     func(int) string { return "/user-dashboard/tabs" },
		"episodes": func(c int) string { return fmt.Sprintf("/user-dashboard/episodes/character/%d/active", c) },
		"factions": func(c int) string { return fmt.Sprintf("/user-dashboard/factions/%d", c) },
	}
	users := []struct {
		name     string
		user     func(f *fixture) int
		owner    func(f *fixture) int
		want     int
		tabsWant int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, func(f *fixture) int { return f.member }, http.StatusUnauthorized, http.StatusUnauthorized},
		{"user without a role", func(f *fixture) int { return f.noRole }, func(f *fixture) int { return f.noRole }, http.StatusForbidden, http.StatusForbidden},
		{"another user's character", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.admin }, http.StatusForbidden, http.StatusOK},
		{"own character", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.member }, http.StatusOK, http.StatusOK},
		{"own character, guest role", func(f *fixture) int { return f.guestUser }, func(f *fixture) int { return f.guestUser }, http.StatusOK, http.StatusOK},
	}
	for name, path := range endpoints {
		for _, u := range users {
			t.Run(name+"/"+u.name, func(t *testing.T) {
				f := newFixture(t)
				character, _ := f.addCharacter(t, f.subA, u.owner(f), "Alpha")
				want := u.want
				if name == "tabs" {
					want = u.tabsWant
				}
				expectStatus(t, f.do(t, "GET", path(character), u.user(f), nil), want)
			})
		}
	}
}

func TestGetDashboardEpisodes_InvalidParams(t *testing.T) {
	f := newFixture(t)
	alpha, _ := f.addCharacter(t, f.subA, f.member, "Alpha")
	mask := f.addMask(t, f.admin, "Not mine")
	tests := []struct {
		name string
		path string
		want int
	}{
		{"unknown group", fmt.Sprintf("/user-dashboard/episodes/character/%d/archived", alpha), http.StatusBadRequest},
		{"unknown kind", fmt.Sprintf("/user-dashboard/episodes/npc/%d/active", alpha), http.StatusBadRequest},
		{"bad id", "/user-dashboard/episodes/character/abc/active", http.StatusBadRequest},
		{"another user's mask", fmt.Sprintf("/user-dashboard/episodes/mask/%d/active", mask), http.StatusForbidden},
		{"character id used as a mask", fmt.Sprintf("/user-dashboard/episodes/mask/%d/active", alpha), http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectStatus(t, f.do(t, "GET", tt.path, f.member, nil), tt.want)
		})
	}
}

// The dashboard lists only what the viewer can read: global role and subforum ACL must both allow it.
func TestDashboard_SubforumACL(t *testing.T) {
	tests := []struct {
		name     string
		user     func(f *fixture) int
		subforum func(f *fixture) int
		setup    func(t *testing.T, f *fixture, user int)
		visible  bool
	}{
		{"role and subforum read", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.subA }, nil, true},
		{"role but no read on the scene's subforum", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.subB }, nil, false},
		{"read on another subforum only (private, not invited)", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.subPrivate }, nil, false},
		{"private subforum, invited", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.subPrivate }, func(t *testing.T, f *fixture, user int) {
			f.exec(t, "INSERT INTO private_subforum_users (subforum_id, user_id) VALUES (?, ?)", f.subPrivate, user)
		}, true},
		{"guest role with subforum read", func(f *fixture) int { return f.guestUser }, func(f *fixture) int { return f.subA }, nil, true},
		{"guest role without subforum read", func(f *fixture) int { return f.guestUser }, func(f *fixture) int { return f.subB }, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			user := tt.user(f)
			if tt.setup != nil {
				tt.setup(t, f, user)
			}
			f.exec(t, "UPDATE users SET date_previous_login = NOW() - INTERVAL 2 DAY WHERE id = ?", user)
			house := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('House', 0, true, 0)")
			alpha, _ := f.addCharacter(t, f.subA, user, "Alpha")
			f.exec(t, "INSERT INTO character_faction (character_id, faction_id) VALUES (?, ?)", alpha, house)
			f.addDashboardEpisode(t, tt.subforum(f), "Scene", Entities.ActiveEpisode, 1, alpha)
			topic := f.addTopic(t, tt.subforum(f), f.admin, Entities.GeneralTopic, "Topic")
			f.exec(t, "INSERT INTO faction_topics (faction_id, topic_id) VALUES (?, ?)", house, topic)

			w := f.do(t, "GET", fmt.Sprintf("/user-dashboard/episodes/character/%d/active", alpha), user, nil)
			expectStatus(t, w, http.StatusOK)
			var page dashboardEpisodePage
			decodeJSON(t, w.Body.Bytes(), &page)
			if got := len(page.Episodes) == 1; got != tt.visible {
				t.Errorf("scene visible = %v, want %v", got, tt.visible)
			}

			w = f.do(t, "GET", fmt.Sprintf("/user-dashboard/factions/%d", alpha), user, nil)
			expectStatus(t, w, http.StatusOK)
			var factions []Entities.DashboardFaction
			decodeJSON(t, w.Body.Bytes(), &factions)
			if len(factions) != 1 {
				t.Fatalf("factions = %+v, want House", factions)
			}
			if got := len(factions[0].NewEpisodes) == 1; got != tt.visible {
				t.Errorf("faction scene visible = %v, want %v", got, tt.visible)
			}
			if got := len(factions[0].Topics) == 1; got != tt.visible {
				t.Errorf("faction topic visible = %v, want %v", got, tt.visible)
			}
		})
	}
}

// unreadTopicsBySubforum maps subforum id to its unread_topics count in a /categories/home response.
func unreadTopicsBySubforum(t *testing.T, body []byte) map[int]int {
	t.Helper()
	var categories []Entities.Category
	decodeJSON(t, body, &categories)
	got := map[int]int{}
	for _, c := range categories {
		for _, s := range c.Subforums {
			got[s.Id] = s.UnreadTopics
			if (s.UnreadTopics > 0) != s.HasNewMessages {
				t.Errorf("subforum %d: has_new_messages = %v with %d unread topics", s.Id, s.HasNewMessages, s.UnreadTopics)
			}
		}
	}
	return got
}

func TestGetHomeCategories_UnreadTopics(t *testing.T) {
	f := newFixture(t)
	neverOpened := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Never opened")
	f.addPost(t, neverOpened, f.admin, "first")
	behind := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Behind")
	seen := f.addPost(t, behind, f.admin, "seen")
	f.addPost(t, behind, f.admin, "new")
	upToDate := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Up to date")
	latest := f.addPost(t, upToDate, f.admin, "seen")
	deleted := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Deleted")
	f.addPost(t, deleted, f.admin, "first")
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deleted)
	f.exec(t, "INSERT INTO user_topic_view (user_id, topic_id, post_id) VALUES (?, ?, ?), (?, ?, ?)",
		f.member, behind, seen, f.member, upToDate, latest)
	hiddenTopic := f.addTopic(t, f.subPrivate, f.admin, Entities.GeneralTopic, "In a hidden subforum")
	f.addPost(t, hiddenTopic, f.admin, "first")
	f.exec(t, "INSERT INTO private_subforum_users (subforum_id, user_id) VALUES (?, ?)", f.subPrivate, f.member)
	f.exec(t, "INSERT INTO user_subforum_settings (user_id, subforum_id, hide_new_posts_index) VALUES (?, ?, 1)", f.member, f.subPrivate)

	w := f.do(t, "GET", "/categories/home", f.member, nil)
	expectStatus(t, w, http.StatusOK)
	got := unreadTopicsBySubforum(t, w.Body.Bytes())
	if got[f.subA] != 2 {
		t.Errorf("subA unread_topics = %d, want 2 (never opened + behind; read and deleted topics don't count)", got[f.subA])
	}
	if got[f.subPrivate] != 0 {
		t.Errorf("subPrivate unread_topics = %d, want 0 (new posts hidden on the index by the user)", got[f.subPrivate])
	}

	w = f.do(t, "GET", "/categories/home", 0, nil)
	expectStatus(t, w, http.StatusOK)
	for id, n := range unreadTopicsBySubforum(t, w.Body.Bytes()) {
		if n != 0 {
			t.Errorf("guest: subforum %d unread_topics = %d, want 0", id, n)
		}
	}
}

func TestGetDashboardFactions_Arcs(t *testing.T) {
	f := newFixture(t)
	house := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('House', 0, true, ?)", Entities.FactionActive)
	alpha, _ := f.addCharacter(t, f.subA, f.member, "Alpha")
	f.exec(t, "INSERT INTO character_faction (character_id, faction_id) VALUES (?, ?)", alpha, house)

	addArc := func(title string, status Entities.ArcStatus, linked bool) int {
		id := f.insert(t, "INSERT INTO arcs (title, description, status, image_url) VALUES (?, 'The long war', ?, '/img/arc.png')", title, status)
		if linked {
			f.exec(t, "INSERT INTO arc_factions (arc_id, faction_id) VALUES (?, ?)", id, house)
		}
		return id
	}
	war := addArc("War", Entities.ActiveArc, true)
	addArc("Pending", Entities.PendingArc, true)
	addArc("Finished", Entities.FinishedArc, true)
	addArc("Other faction", Entities.ActiveArc, false)
	f.exec(t, "INSERT INTO arc_game_masters (arc_id, user_id) VALUES (?, ?), (?, ?)", war, f.member, war, f.admin)

	inArc := func(subforum int, name string, status Entities.EpisodeStatus) int {
		episode, topic := f.addDashboardEpisode(t, subforum, name, status, 1)
		f.exec(t, "INSERT INTO arc_episodes (arc_id, episode_id) VALUES (?, ?)", war, episode)
		return topic
	}
	inArc(f.subA, "Open", Entities.ActiveEpisode)
	inArc(f.subA, "Done", Entities.FinishedEpisode)
	deleted := inArc(f.subA, "Deleted", Entities.ActiveEpisode)
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deleted)
	inArc(f.subB, "Unreadable", Entities.ActiveEpisode)

	w := f.do(t, "GET", fmt.Sprintf("/user-dashboard/factions/%d", alpha), f.member, nil)
	expectStatus(t, w, http.StatusOK)
	var factions []Entities.DashboardFaction
	decodeJSON(t, w.Body.Bytes(), &factions)
	if len(factions) != 1 {
		t.Fatalf("factions = %+v, want House", factions)
	}
	arcs := factions[0].Arcs
	if len(arcs) != 1 || arcs[0].Title != "War" {
		t.Fatalf("arcs = %+v, want only the active, linked War arc", arcs)
	}
	got := arcs[0]
	if got.TotalScenes != 2 || got.OpenScenes != 1 {
		t.Errorf("scenes = %d total / %d open, want 2 / 1 (deleted and unreadable scenes left out)", got.TotalScenes, got.OpenScenes)
	}
	if strings.Join(got.GameMasters, ",") != "admin,member" {
		t.Errorf("game masters = %v, want [admin member]", got.GameMasters)
	}
	if got.ImageURL == nil || *got.ImageURL != "/img/arc.png" || got.Description == nil || *got.Description != "The long war" {
		t.Errorf("image/description = %v / %v", got.ImageURL, got.Description)
	}
}

func createPermissionsBySubforum(t *testing.T, body []byte) map[int]Entities.SubforumCreatePermissions {
	t.Helper()
	var list []Entities.SubforumCreatePermissions
	decodeJSON(t, body, &list)
	bySubforum := map[int]Entities.SubforumCreatePermissions{}
	for _, p := range list {
		bySubforum[p.SubforumId] = p
	}
	return bySubforum
}

func TestGetDashboardCreatePermissions(t *testing.T) {
	f := newFixture(t)
	f.grantSubforum(t, roleUser, f.subA, "subforum_create_lore_topic")
	f.grantSubforum(t, roleUser, f.subB, "subforum_read")
	invited := f.addUser(t, "invited")
	f.exec(t, "INSERT INTO private_subforum_users (subforum_id, user_id) VALUES (?, ?)", f.subPrivate, invited)
	f.exec(t, "INSERT INTO user_role (user_id, role_id) VALUES (?, ?)", invited, roleGuest)

	all := Entities.SubforumCreatePermissions{General: true, Episode: true, Character: true, WantedCharacter: true}
	withLore := all
	withLore.Lore = true
	tests := []struct {
		name string
		user func() int
		want map[int]Entities.SubforumCreatePermissions
	}{
		{"role permissions", func() int { return f.member }, map[int]Entities.SubforumCreatePermissions{
			f.subA: withLore, f.subPrivate: all,
		}},
		{"admin sees only own role grants", func() int { return f.admin }, map[int]Entities.SubforumCreatePermissions{
			f.subA: withLore, f.subB: all, f.subPrivate: all,
		}},
		{"private subforum member", func() int { return invited }, map[int]Entities.SubforumCreatePermissions{
			f.subA:       all,
			f.subPrivate: {General: true, Episode: true, Lore: true},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", "/user-dashboard/create-permissions", tt.user(), nil)
			expectStatus(t, w, http.StatusOK)
			got := createPermissionsBySubforum(t, w.Body.Bytes())
			if len(got) != len(tt.want) {
				t.Errorf("got %d subforums %+v, want %d", len(got), got, len(tt.want))
			}
			for id, want := range tt.want {
				want.SubforumId = id
				if got[id] != want {
					t.Errorf("subforum %d: got %+v, want %+v", id, got[id], want)
				}
			}
		})
	}
}

func TestGetDashboardCreatePermissions_Access(t *testing.T) {
	f := newFixture(t)
	expectStatus(t, f.do(t, "GET", "/user-dashboard/create-permissions", 0, nil), http.StatusUnauthorized)
	expectStatus(t, f.do(t, "GET", "/user-dashboard/create-permissions", f.noRole, nil), http.StatusForbidden)
}

func TestGetDashboardTabs_Avatars(t *testing.T) {
	f := newFixture(t)
	own, _ := f.addCharacter(t, f.subA, f.member, "A own avatar")
	fromProfile, _ := f.addCharacter(t, f.subA, f.member, "B profile avatar")
	f.addCharacter(t, f.subA, f.member, "C no avatar")
	f.exec(t, "UPDATE character_base SET avatar = '/own.jpg' WHERE id = ?", own)
	f.exec(t, "UPDATE character_profile_base SET avatar = '/profile-own.jpg' WHERE character_id = ?", own)
	f.exec(t, "UPDATE character_profile_base SET avatar = '/profile.jpg' WHERE character_id = ?", fromProfile)
	mask := f.addMask(t, f.member, "D mask")
	f.exec(t, "UPDATE character_profile_base SET avatar = '' WHERE id = ?", mask)
	episode, _ := f.addDashboardEpisode(t, f.subA, "Live", Entities.ActiveEpisode, 1)
	f.exec(t, "INSERT INTO episode_mask (episode_id, mask_id) VALUES (?, ?)", episode, mask)

	w := f.do(t, "GET", "/user-dashboard/tabs", f.member, nil)
	expectStatus(t, w, http.StatusOK)
	var tabs []Entities.DashboardTab
	decodeJSON(t, w.Body.Bytes(), &tabs)

	got := make([]string, len(tabs))
	for i, tab := range tabs {
		avatar := "<nil>"
		if tab.Avatar != nil {
			avatar = *tab.Avatar
		}
		got[i] = tab.Name + "=" + avatar
	}
	want := "A own avatar=/own.jpg,B profile avatar=/profile.jpg,C no avatar=<nil>,D mask=<nil>"
	if strings.Join(got, ",") != want {
		t.Errorf("tabs = %q, want %q", strings.Join(got, ","), want)
	}
}
