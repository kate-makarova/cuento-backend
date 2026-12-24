package test

import (
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

type loggedStatusChange struct {
	date     string
	oldState Entities.EpisodeStatus
	newState Entities.EpisodeStatus
}

// Stats for November 2026: only an episode's last status change inside the month counts.
func TestGameStats_LastEpisodeStatusChangeInRange(t *testing.T) {
	const (
		active   = Entities.ActiveEpisode
		inactive = Entities.InactiveEpisode
		finished = Entities.FinishedEpisode
	)
	tests := []struct {
		name         string
		changes      []loggedStatusChange
		wantFinished int
		wantArchived int
	}{
		{"no changes", nil, 0, 0},
		{"archived", []loggedStatusChange{{"2026-11-05", active, inactive}}, 0, 1},
		{"finished", []loggedStatusChange{{"2026-11-05", active, finished}}, 1, 0},
		{"archived then reopened", []loggedStatusChange{{"2026-11-05", active, inactive}, {"2026-11-06", inactive, active}}, 0, 0},
		{"finished then reopened", []loggedStatusChange{{"2026-11-05", active, finished}, {"2026-11-06", finished, active}}, 0, 0},
		{"archived, reopened, archived again", []loggedStatusChange{{"2026-11-05", active, inactive}, {"2026-11-06", inactive, active}, {"2026-11-07", active, inactive}}, 0, 1},
		{"finished then archived", []loggedStatusChange{{"2026-11-05", active, finished}, {"2026-11-06", finished, inactive}}, 0, 1},
		{"reopened after the range", []loggedStatusChange{{"2026-11-05", active, inactive}, {"2026-12-02", inactive, active}}, 0, 1},
		{"archived before the range, reopened in it", []loggedStatusChange{{"2026-10-05", active, inactive}, {"2026-11-06", inactive, active}}, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			faction := f.addFaction(t, "North", nil, 0, nil)
			first, _ := f.addCharacter(t, f.subA, f.member, "First")
			second, _ := f.addCharacter(t, f.subA, f.admin, "Second")
			for _, character := range []int{first, second} {
				f.exec(t, "INSERT INTO character_faction (character_id, faction_id) VALUES (?, ?)", character, faction)
			}
			_, topicID := f.addEpisode(t, "Scene", first, second)
			// Created outside the range, so the faction is listed only for its status changes.
			f.exec(t, "UPDATE topics SET date_created = '2026-09-01' WHERE id = ?", topicID)
			for _, change := range tt.changes {
				f.exec(t, `INSERT INTO topic_activity_log (topic_id, event, old_state, new_state, date)
					VALUES (?, 'episode_status_changed', ?, ?, ?)`, topicID, change.oldState, change.newState, change.date)
			}

			var overall Controllers.OverallStatsResponse
			novemberStats(t, f, Controllers.GetOverallStats, &overall)
			if overall.FinishedEpisodes != tt.wantFinished || overall.InactivatedEpisodes != tt.wantArchived {
				t.Errorf("overall finished/inactivated = %d/%d, want %d/%d",
					overall.FinishedEpisodes, overall.InactivatedEpisodes, tt.wantFinished, tt.wantArchived)
			}

			var factions []Controllers.FactionEpisodeStats
			novemberStats(t, f, Controllers.GetEpisodesByFaction, &factions)
			if tt.wantFinished+tt.wantArchived == 0 {
				if len(factions) != 0 {
					t.Errorf("factions = %+v, want none", factions)
				}
				return
			}
			if len(factions) != 1 || factions[0].Finished != tt.wantFinished || factions[0].Archived != tt.wantArchived {
				t.Errorf("factions = %+v, want one with finished/archived %d/%d", factions, tt.wantFinished, tt.wantArchived)
			}
		})
	}
}

func TestGameStats_ReopeningThroughEndpointLowersCounter(t *testing.T) {
	f := newFixture(t)
	character, _ := f.addCharacter(t, f.subA, f.member, "Hero")
	episodeID, _ := f.addEpisode(t, "Scene", character)

	steps := []struct {
		status Entities.EpisodeStatus
		want   int
	}{
		{Entities.InactiveEpisode, 1},
		{Entities.ActiveEpisode, 0},
	}
	for _, step := range steps {
		w := f.do(t, "POST", fmt.Sprintf("/episode/%d/status", episodeID), f.member, map[string]int{"status": int(step.status)})
		expectStatus(t, w, http.StatusOK)
		if got := overallStats(t, f).InactivatedEpisodes; got != step.want {
			t.Errorf("inactivated_episodes after status %d = %d, want %d", step.status, got, step.want)
		}
	}
}

func novemberStats(t *testing.T, f *fixture, handler func(*gin.Context, *sql.DB), into interface{}) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/stats?date_from=2026-11-01&date_to=2026-11-30", nil)
	handler(c, f.db)
	expectStatus(t, w, http.StatusOK)
	if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
		t.Fatalf("decoding stats: %v", err)
	}
}
