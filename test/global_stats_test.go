package test

import (
	"bytes"
	"cuento-backend/config"
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"encoding/json"
	"strings"
	"testing"
)

func statValue(t *testing.T, f *fixture, name string) int {
	t.Helper()
	return f.count(t, "SELECT stat_value FROM global_stats WHERE stat_name = ?", name)
}

// newRecountFixture builds a forum whose stored totals are all wrong:
// 4 active users + 1 banned, 3 characters (2 active) + 1 with a deleted sheet, 1 live and 1 deleted scene,
// live/deleted topics and posts.
func newRecountFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t) // users: member, guest-role, admin, no-role
	banned := f.addUser(t, "banned")
	f.exec(t, "UPDATE users SET user_status = ? WHERE id = ?", Entities.ArchivedUser, banned)

	_, sheetTopic := f.addCharacter(t, f.subA, f.member, "Hero")
	f.addCharacter(t, f.subA, f.admin, "Villain")
	retired, _ := f.addCharacter(t, f.subA, f.member, "Retired")
	f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.InactiveCharacter, retired)
	_, deletedSheet := f.addCharacter(t, f.subA, f.member, "Deleted") // active, but its sheet topic is deleted
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deletedSheet)

	scene := f.addTopic(t, f.subA, f.member, Entities.EpisodeTopic, "Scene")
	f.exec(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, 'Scene')", scene)
	deletedScene := f.addTopic(t, f.subA, f.member, Entities.EpisodeTopic, "Gone scene")
	f.exec(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, 'Gone scene')", deletedScene)
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deletedScene)
	general := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Chat")

	f.addPost(t, scene, f.member, "scene post 1")
	f.addPost(t, scene, f.member, "scene post 2")
	gone := f.addPost(t, scene, f.member, "deleted scene post")
	f.exec(t, "UPDATE posts SET is_deleted = 1 WHERE id = ?", gone)
	f.addPost(t, deletedScene, f.member, "post in a deleted scene") // not yet marked deleted
	f.addPost(t, general, f.member, "chat")
	f.addPost(t, sheetTopic, f.member, "sheet")

	f.exec(t, "UPDATE global_stats SET stat_value = 999, stat_secondary = 'stale' WHERE stat_name IN ('total_user_number', 'total_character_number', 'total_active_character_number', 'total_episode_number', 'total_topic_number', 'total_post_number', 'total_episode_post_number', 'last_user')")
	return f
}

func TestRecountGlobalStats(t *testing.T) {
	f := newRecountFixture(t)
	newestActive := f.addUser(t, "zara")
	newestBanned := f.addUser(t, "zz-banned")
	f.exec(t, "UPDATE users SET user_status = ? WHERE id = ?", Entities.ArchivedUser, newestBanned)

	changes, err := Services.RecountGlobalStats(f.db)
	if err != nil {
		t.Fatalf("RecountGlobalStats: %v", err)
	}

	want := map[string]int{
		"total_user_number":             5, // member, guest-role, admin, no-role, zara
		"total_character_number":        3,
		"total_active_character_number": 2,
		"total_episode_number":          1,
		"total_topic_number":            5, // 3 character sheets, the live scene and the chat
		"total_post_number":             4, // 2 scene posts, chat, sheet
		"total_episode_post_number":     2,
		"last_user":                     newestActive,
	}
	if len(changes) != len(want) {
		t.Errorf("got %d changes, want %d", len(changes), len(want))
	}
	for _, ch := range changes {
		if ch.Old != 999 {
			t.Errorf("%s old = %d, want 999", ch.Name, ch.Old)
		}
		if int(ch.New) != want[ch.Name] {
			t.Errorf("%s reported new = %d, want %d", ch.Name, ch.New, want[ch.Name])
		}
		if got := statValue(t, f, ch.Name); got != want[ch.Name] {
			t.Errorf("%s stored = %d, want %d", ch.Name, got, want[ch.Name])
		}
	}
	var name string
	if err := f.db.QueryRow("SELECT stat_secondary FROM global_stats WHERE stat_name = 'last_user'").Scan(&name); err != nil || name != "zara" {
		t.Errorf("last_user name = %q (%v), want zara", name, err)
	}
}

func TestRecountGlobalStats_MissingRowsAndNoUsers(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "DELETE FROM users WHERE id > 1")
	f.exec(t, "DELETE FROM global_stats WHERE stat_name IN ('total_topic_number', 'last_user')")

	changes, err := Services.RecountGlobalStats(f.db)
	if err != nil {
		t.Fatalf("RecountGlobalStats: %v", err)
	}
	for _, ch := range changes {
		if ch.New != 0 {
			t.Errorf("%s = %d on an empty forum, want 0", ch.Name, ch.New)
		}
	}
	if got := f.count(t, "SELECT COUNT(*) FROM global_stats WHERE stat_name IN ('total_topic_number', 'last_user')"); got != 2 {
		t.Errorf("missing rows were not recreated (found %d of 2)", got)
	}
}

func TestRecountTotalsCommand(t *testing.T) {
	f := newRecountFixture(t)
	cfg := config.LoadDBConfig()
	cfg.Name = "cuento_test"

	var out bytes.Buffer
	if err := Services.RecountTotalsCommand(cfg, &out); err != nil {
		t.Fatalf("RecountTotalsCommand: %v", err)
	}
	var report struct {
		Totals []Services.GlobalStatChange `json:"totals"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("output is not the JSON report: %v (%q)", err, out.String())
	}
	if len(report.Totals) != 8 {
		t.Errorf("report has %d totals, want 8", len(report.Totals))
	}
	if got := statValue(t, f, "total_user_number"); got != 4 {
		t.Errorf("total_user_number = %d, want 4", got)
	}
}

func TestRecountTotalsCommand_DatabaseUnreachable(t *testing.T) {
	t.Parallel()
	cfg := &config.DBConfig{User: "nobody", Password: "x", Host: "127.0.0.1", Port: "1", Name: "nowhere"}
	var out bytes.Buffer
	err := Services.RecountTotalsCommand(cfg, &out)
	if err == nil || !strings.Contains(err.Error(), "connecting to database nowhere") {
		t.Errorf("err = %v, want a connection error naming the database", err)
	}
	if out.Len() != 0 {
		t.Errorf("wrote output on failure: %q", out.String())
	}
}
