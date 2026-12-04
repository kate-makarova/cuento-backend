package test

import (
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"cuento-backend/src/EventHandlers"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func (f *fixture) addEpisode(t *testing.T, name string, characterIDs ...int) (episodeID, topicID int) {
	t.Helper()
	topicID = f.addTopic(t, f.subA, f.member, Entities.EpisodeTopic, name)
	episodeID = f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, ?)", topicID, name)
	for _, characterID := range characterIDs {
		f.exec(t, "INSERT INTO episode_character (episode_id, character_id) VALUES (?, ?)", episodeID, characterID)
	}
	return episodeID, topicID
}

// Auto-deactivated episodes used to get no topic_activity_log row, so the game stats
// "inactivated scenes" counter stayed at 0.
func TestDeactivateTwoPersonEpisodes(t *testing.T) {
	f := newFixture(t)
	leaving, _ := f.addCharacter(t, f.subA, f.member, "Leaving")
	partner, _ := f.addCharacter(t, f.subA, f.admin, "Partner")
	third, _ := f.addCharacter(t, f.subA, f.admin, "Third")

	duo, duoTopic := f.addEpisode(t, "Duo", leaving, partner)
	trio, _ := f.addEpisode(t, "Trio", leaving, partner, third)
	finished, _ := f.addEpisode(t, "Finished duo", leaving, partner)
	f.exec(t, "UPDATE episode_base SET episode_status = ? WHERE id = ?", Entities.FinishedEpisode, finished)
	others, _ := f.addEpisode(t, "Others", partner, third)

	if err := EventHandlers.DeactivateTwoPersonEpisodes(f.db, leaving); err != nil {
		t.Fatalf("DeactivateTwoPersonEpisodes: %v", err)
	}

	wantStatus := map[int]Entities.EpisodeStatus{
		duo:      Entities.InactiveEpisode,
		trio:     Entities.ActiveEpisode,
		finished: Entities.FinishedEpisode,
		others:   Entities.ActiveEpisode,
	}
	for id, want := range wantStatus {
		if got := f.count(t, "SELECT episode_status FROM episode_base WHERE id = ?", id); got != int(want) {
			t.Errorf("episode %d status = %d, want %d", id, got, want)
		}
	}
	if got := f.count(t, "SELECT status FROM topics WHERE id = ?", duoTopic); got != int(Entities.InactiveTopic) {
		t.Errorf("duo topic status = %d, want %d", got, Entities.InactiveTopic)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM topic_activity_log
		WHERE topic_id = ? AND event = 'episode_status_changed' AND old_state = ? AND new_state = ? AND user_id IS NULL`,
		duoTopic, Entities.ActiveEpisode, Entities.InactiveEpisode); got != 1 {
		t.Errorf("activity log rows for the duo = %d, want 1", got)
	}
	if got := f.count(t, "SELECT COUNT(*) FROM topic_activity_log"); got != 1 {
		t.Errorf("activity log rows in total = %d, want 1", got)
	}

	if got := overallStats(t, f).InactivatedEpisodes; got != 1 {
		t.Errorf("game stats inactivated_episodes = %d, want 1", got)
	}
}

func TestDeactivateTwoPersonEpisodes_DatabaseError(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "RENAME TABLE episode_base TO episode_base_unavailable")

	if err := EventHandlers.DeactivateTwoPersonEpisodes(f.db, 1); err == nil {
		t.Error("expected an error when the episode table is missing")
	}
}

func overallStats(t *testing.T, f *fixture) Controllers.OverallStatsResponse {
	t.Helper()
	today := time.Now().Format("2006-01-02")
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/stats?date_from="+today+"&date_to="+today, nil)
	Controllers.GetOverallStats(c, f.db)
	expectStatus(t, w, 200)
	var stats Controllers.OverallStatsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decoding stats: %v", err)
	}
	return stats
}
