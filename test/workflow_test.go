package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/EventHandlers"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

var registerWorkflowHandlers sync.Once

// useWorkflows subscribes the workflow dispatcher; tests do not register event handlers by default.
func useWorkflows(t *testing.T) {
	t.Helper()
	registerWorkflowHandlers.Do(EventHandlers.RegisterWorkflowEventHandlers)
}

// addMoveWorkflow adds a MoveTopic workflow; eventConfig nil stores SQL NULL.
func (f *fixture) addMoveWorkflow(t *testing.T, eventName, subforumIDs string, targetSubforumID int, eventConfig interface{}) int {
	t.Helper()
	config, _ := json.Marshal(map[string]int{"target_subforum_id": targetSubforumID})
	var eventConfigArg interface{}
	if eventConfig != nil {
		raw, _ := json.Marshal(eventConfig)
		eventConfigArg = raw
	}
	return f.insert(t, "INSERT INTO workflows (event_name, subforum_ids, handler_function, config, event_config) VALUES (?, ?, 'MoveTopic', ?, ?)",
		eventName, subforumIDs, config, eventConfigArg)
}

func (f *fixture) addWantedCharacter(t *testing.T, subforumID, authorID int, name string, status Entities.WantedCharacterStatus) (wantedID, topicID int) {
	t.Helper()
	topicID = f.addTopic(t, subforumID, authorID, Entities.WantedCharacterTopic, name)
	wantedID = f.insert(t, "INSERT INTO wanted_character_base (name, author_user_id, topic_id, wanted_character_status) VALUES (?, ?, ?, ?)",
		name, authorID, topicID, status)
	return wantedID, topicID
}

func (f *fixture) topicSubforum(t *testing.T, topicID int) int {
	t.Helper()
	return f.count(t, "SELECT subforum_id FROM topics WHERE id = ?", topicID)
}

// expectMovedTo waits for the asynchronous workflow to move the topic.
func (f *fixture) expectMovedTo(t *testing.T, topicID, subforumID int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for f.topicSubforum(t, topicID) != subforumID {
		if time.Now().After(deadline) {
			t.Fatalf("topic %d is in subforum %d, want it moved to %d", topicID, f.topicSubforum(t, topicID), subforumID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// expectStaysIn gives the asynchronous dispatcher time to act, then checks nothing moved.
func (f *fixture) expectStaysIn(t *testing.T, topicID, subforumID int) {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	if got := f.topicSubforum(t, topicID); got != subforumID {
		t.Errorf("topic %d moved to subforum %d, want it to stay in %d", topicID, got, subforumID)
	}
}

func status(s int) map[string]interface{} { return map[string]interface{}{"new_status": s} }
func statusChange(old, s int) map[string]interface{} {
	return map[string]interface{}{"old_status": old, "new_status": s}
}

// Every path that changes an episode, wanted character or character sheet status runs
// the matching workflow on that record's topic.
func TestWorkflowTriggers_RunOnStatusChange(t *testing.T) {
	tests := []struct {
		name  string
		event string
		// filter is the workflow's event_config
		filter interface{}
		// setup creates the record in f.subA and returns its topic and a function that changes its status
		setup func(t *testing.T, f *fixture) (topicID int, change func())
	}{
		{
			name: "scene deactivated", event: "EpisodeStatusChanged", filter: statusChange(int(Entities.ActiveEpisode), int(Entities.InactiveEpisode)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				episodeID, topicID := f.addEpisode(t, "Scene")
				return topicID, func() {
					expectStatus(t, f.do(t, "POST", fmt.Sprintf("/episode/deactivate/%d", episodeID), f.admin, nil), http.StatusOK)
				}
			},
		},
		{
			name: "scene finished by a participant", event: "EpisodeStatusChanged", filter: status(int(Entities.FinishedEpisode)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				characterID, _ := f.addCharacter(t, f.subA, f.member, "Participant")
				episodeID, topicID := f.addEpisode(t, "Scene", characterID)
				return topicID, func() {
					expectStatus(t, f.do(t, "POST", fmt.Sprintf("/episode/%d/status", episodeID), f.member,
						map[string]int{"status": int(Entities.FinishedEpisode)}), http.StatusOK)
				}
			},
		},
		{
			name: "scene activated", event: "EpisodeStatusChanged", filter: status(int(Entities.ActiveEpisode)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				episodeID, topicID := f.addEpisode(t, "Scene")
				f.exec(t, "UPDATE episode_base SET episode_status = ? WHERE id = ?", Entities.InactiveEpisode, episodeID)
				return topicID, func() {
					expectStatus(t, f.do(t, "POST", fmt.Sprintf("/episode/activate/%d", episodeID), f.admin, nil), http.StatusOK)
				}
			},
		},
		{
			name: "two-person scene auto-deactivated", event: "EpisodeStatusChanged", filter: status(int(Entities.InactiveEpisode)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				leaving, _ := f.addCharacter(t, f.subB, f.member, "Leaving")
				partner, _ := f.addCharacter(t, f.subB, f.admin, "Partner")
				_, topicID := f.addEpisode(t, "Duo", leaving, partner)
				return topicID, func() {
					if err := EventHandlers.DeactivateTwoPersonEpisodes(f.db, leaving); err != nil {
						t.Fatalf("DeactivateTwoPersonEpisodes: %v", err)
					}
				}
			},
		},
		{
			name: "wanted character deactivated", event: "WantedCharacterStatusChanged", filter: status(int(Entities.InactiveWantedCharacter)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				wantedID, topicID := f.addWantedCharacter(t, f.subA, f.member, "Wanted", Entities.ActiveWantedCharacter)
				return topicID, func() {
					expectStatus(t, f.do(t, "POST", fmt.Sprintf("/wanted-character/deactivate/%d", wantedID), f.admin, nil), http.StatusOK)
				}
			},
		},
		{
			name: "wanted character activated", event: "WantedCharacterStatusChanged",
			filter: statusChange(int(Entities.InactiveWantedCharacter), int(Entities.ActiveWantedCharacter)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				wantedID, topicID := f.addWantedCharacter(t, f.subA, f.member, "Wanted", Entities.InactiveWantedCharacter)
				return topicID, func() {
					expectStatus(t, f.do(t, "POST", fmt.Sprintf("/wanted-character/activate/%d", wantedID), f.admin, nil), http.StatusOK)
				}
			},
		},
		{
			// ActivateWantedCharacter reopened the topic without announcing it until this branch.
			name: "wanted character activation reopens its topic", event: "TopicStatusChanged",
			filter: statusChange(int(Entities.InactiveTopic), int(Entities.ActiveTopic)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				wantedID, topicID := f.addWantedCharacter(t, f.subA, f.member, "Wanted", Entities.InactiveWantedCharacter)
				f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.InactiveTopic, topicID)
				return topicID, func() {
					expectStatus(t, f.do(t, "POST", fmt.Sprintf("/wanted-character/activate/%d", wantedID), f.admin, nil), http.StatusOK)
				}
			},
		},
		{
			name: "character sheet declined", event: "CharacterStatusChanged",
			filter: statusChange(int(Entities.PendingCharacter), int(Entities.DeclinedCharacter)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				characterID, topicID := f.addCharacter(t, f.subA, f.member, "Applicant")
				f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.PendingCharacter, characterID)
				return topicID, func() {
					expectStatus(t, f.do(t, "POST", fmt.Sprintf("/character/decline/%d", characterID), f.admin, nil), http.StatusOK)
				}
			},
		},
		{
			// Archiving used to announce only characters that were active.
			name: "pending character sheet archived with its owner", event: "CharacterStatusChanged",
			filter: statusChange(int(Entities.PendingCharacter), int(Entities.InactiveCharacter)),
			setup: func(t *testing.T, f *fixture) (int, func()) {
				characterID, topicID := f.addCharacter(t, f.subA, f.member, "Applicant")
				f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.PendingCharacter, characterID)
				return topicID, func() { expectStatus(t, f.do(t, "POST", "/user/archive", f.member, nil), http.StatusOK) }
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			useWorkflows(t)
			topicID, change := tt.setup(t, f)
			source := f.topicSubforum(t, topicID)
			target := f.subPrivate
			f.addMoveWorkflow(t, tt.event, fmt.Sprint(source), target, tt.filter)

			change()

			f.expectMovedTo(t, topicID, target)
		})
	}
}

// The workflow's subforum list and old/new status filters decide whether it runs.
func TestWorkflowTriggers_Filters(t *testing.T) {
	tests := []struct {
		name          string
		subforums     func(f *fixture) string
		filter        interface{}
		startInactive bool
		wantCode      int
		wantMoved     bool
	}{
		{"no filter runs on any change", func(f *fixture) string { return fmt.Sprint(f.subA) }, nil, false, http.StatusOK, true},
		{"explicit 'any' runs on any change", func(f *fixture) string { return fmt.Sprint(f.subA) }, map[string]interface{}{"old_status": nil, "new_status": nil}, false, http.StatusOK, true},
		{"subforum in a longer list", func(f *fixture) string { return fmt.Sprintf("%d, %d", f.subB, f.subA) }, nil, false, http.StatusOK, true},
		{"other subforum", func(f *fixture) string { return fmt.Sprint(f.subB) }, nil, false, http.StatusOK, false},
		{"new status differs", func(f *fixture) string { return fmt.Sprint(f.subA) }, status(int(Entities.FinishedEpisode)), false, http.StatusOK, false},
		{"old status differs", func(f *fixture) string { return fmt.Sprint(f.subA) }, statusChange(int(Entities.FinishedEpisode), int(Entities.InactiveEpisode)), false, http.StatusOK, false},
		// No row changes, so the endpoint answers 404 and announces nothing.
		{"unchanged status runs nothing", func(f *fixture) string { return fmt.Sprint(f.subA) }, nil, true, http.StatusNotFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			useWorkflows(t)
			episodeID, topicID := f.addEpisode(t, "Scene")
			if tt.startInactive {
				f.exec(t, "UPDATE episode_base SET episode_status = ? WHERE id = ?", Entities.InactiveEpisode, episodeID)
			}
			f.addMoveWorkflow(t, "EpisodeStatusChanged", tt.subforums(f), f.subPrivate, tt.filter)

			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/episode/deactivate/%d", episodeID), f.admin, nil), tt.wantCode)

			if tt.wantMoved {
				f.expectMovedTo(t, topicID, f.subPrivate)
			} else {
				f.expectStaysIn(t, topicID, f.subA)
			}
		})
	}
}

// A workflow for one trigger ignores the others, even on the same topic.
func TestWorkflowTriggers_OtherEventIgnored(t *testing.T) {
	f := newFixture(t)
	useWorkflows(t)
	wantedID, topicID := f.addWantedCharacter(t, f.subA, f.member, "Wanted", Entities.ActiveWantedCharacter)
	f.addMoveWorkflow(t, "EpisodeStatusChanged", fmt.Sprint(f.subA), f.subPrivate, nil)
	f.addMoveWorkflow(t, "CharacterStatusChanged", fmt.Sprint(f.subA), f.subPrivate, nil)

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/wanted-character/deactivate/%d", wantedID), f.admin, nil), http.StatusOK)

	f.expectStaysIn(t, topicID, f.subA)
}

func TestAdminWorkflowEndpoints_Permissions(t *testing.T) {
	body := map[string]interface{}{
		"event_name":       "CharacterStatusChanged",
		"subforum_ids":     "1",
		"handler_function": "MoveTopic",
		"config":           map[string]int{"target_subforum_id": 2},
		"event_config":     statusChange(int(Entities.PendingCharacter), int(Entities.ActiveCharacter)),
	}
	requests := []struct {
		name, method, path string
		body               interface{}
		success            int
	}{
		{"list", "GET", "/admin/workflow/list", nil, http.StatusOK},
		{"create", "POST", "/admin/workflow/create", body, http.StatusCreated},
		{"update", "POST", "/admin/workflow/update/%d", map[string]string{"subforum_ids": "1,2"}, http.StatusOK},
		{"delete", "DELETE", "/admin/workflow/delete/%d", nil, http.StatusOK},
	}
	for _, r := range requests {
		t.Run(r.name, func(t *testing.T) {
			f := newFixture(t)
			id := f.addMoveWorkflow(t, "TopicFull", "1", 2, nil)
			path := r.path
			if strings.Contains(path, "%d") {
				path = fmt.Sprintf(path, id)
			}

			expectStatus(t, f.do(t, r.method, path, 0, r.body), http.StatusUnauthorized)
			expectStatus(t, f.do(t, r.method, path, f.member, r.body), http.StatusForbidden)
			expectStatus(t, f.do(t, r.method, path, f.noRole, r.body), http.StatusForbidden)
			if total, unchanged := f.count(t, "SELECT COUNT(*) FROM workflows"),
				f.count(t, "SELECT COUNT(*) FROM workflows WHERE id = ? AND subforum_ids = '1'", id); total != 1 || unchanged != 1 {
				t.Fatalf("rejected requests changed the workflows table: %d rows, fixture row unchanged: %d", total, unchanged)
			}
			expectStatus(t, f.do(t, r.method, path, f.admin, r.body), r.success)
		})
	}
}

// The new triggers' old/new status filter is stored and returned as sent.
func TestAdminWorkflowEndpoints_StatusFilterRoundTrip(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, "POST", "/admin/workflow/create", f.admin, map[string]interface{}{
		"event_name":       "WantedCharacterStatusChanged",
		"subforum_ids":     fmt.Sprint(f.subA),
		"handler_function": "MoveTopic",
		"config":           map[string]int{"target_subforum_id": f.subB},
		"event_config":     map[string]interface{}{"old_status": 1, "new_status": nil},
	})
	expectStatus(t, w, http.StatusCreated)
	var created Entities.Workflow
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decoding workflow: %v", err)
	}
	if created.EventName != "WantedCharacterStatusChanged" || created.EventConfig == nil {
		t.Fatalf("unexpected workflow %+v", created)
	}
	var filter map[string]interface{}
	if err := json.Unmarshal(*created.EventConfig, &filter); err != nil {
		t.Fatalf("decoding event_config: %v", err)
	}
	if filter["old_status"] != float64(1) || filter["new_status"] != nil {
		t.Errorf("event_config = %v, want old_status 1 and new_status null", filter)
	}

	w = f.do(t, "POST", fmt.Sprintf("/admin/workflow/update/%d", created.Id), f.admin, map[string]interface{}{
		"event_config": map[string]interface{}{"old_status": nil, "new_status": 0},
	})
	expectStatus(t, w, http.StatusOK)
	if got := f.count(t, "SELECT JSON_EXTRACT(event_config, '$.new_status') FROM workflows WHERE id = ?", created.Id); got != 0 {
		t.Errorf("stored new_status = %d, want 0", got)
	}
}
