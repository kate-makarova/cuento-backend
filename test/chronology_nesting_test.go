package test

import (
	"cuento-backend/src/Entities"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func eventGroup(title string, year int) map[string]interface{} {
	return map[string]interface{}{"title": title, "date": gregorianDate(year, "May", 1), "is_event_group": true}
}

func nestedIn(body map[string]interface{}, parentID int) map[string]interface{} {
	body["parent_event_group"] = parentID
	return body
}

func (f *chronologyFixture) eventLevel(t *testing.T, eventID int) int {
	t.Helper()
	return f.count(t, "SELECT level FROM chronology_events WHERE id = ?", eventID)
}

// chronologyTree is a chronology with War (group, 1200) holding Skirmish (1201) and Siege
// (group, 1202), which holds Breach (1203), plus a top-level Founding (1100).
type chronologyTree struct {
	chronology, founding, war, skirmish, siege, breach int
}

func (f *chronologyFixture) addChronologyTree(t *testing.T) chronologyTree {
	t.Helper()
	var tr chronologyTree
	tr.chronology = f.addChronology(t, f.member, "ep_date", "ep_summary")
	tr.founding = f.createEvent(t, tr.chronology, f.member, manualEvent("Founding", 1100))
	tr.war = f.createEvent(t, tr.chronology, f.member, eventGroup("War", 1200))
	tr.skirmish = f.createEvent(t, tr.chronology, f.member, nestedIn(manualEvent("Skirmish", 1201), tr.war))
	tr.siege = f.createEvent(t, tr.chronology, f.member, nestedIn(eventGroup("Siege", 1202), tr.war))
	tr.breach = f.createEvent(t, tr.chronology, f.member, nestedIn(manualEvent("Breach", 1203), tr.siege))
	return tr
}

func TestChronologyEvent_NestedTimeline(t *testing.T) {
	f := newChronologyFixture(t)
	tr := f.addChronologyTree(t)

	for id, want := range map[int]int{tr.founding: 0, tr.war: 0, tr.skirmish: 1, tr.siege: 1, tr.breach: 2} {
		if got := f.eventLevel(t, id); got != want {
			t.Errorf("level of event %d = %d, want %d", id, got, want)
		}
	}

	tests := []struct {
		order, top, war string
	}{
		{"?order=asc", "Founding,War", "Skirmish,Siege"},
		{"", "War,Founding", "Siege,Skirmish"},
	}
	for _, tt := range tests {
		events := f.timeline(t, tr.chronology, 0, tt.order).Events
		if eventTitles(events) != tt.top {
			t.Fatalf("%q: top level = %s, want %s", tt.order, eventTitles(events), tt.top)
		}
		var war Entities.ChronologyEvent
		for _, ev := range events {
			if ev.Title == "War" {
				war = ev
			}
		}
		if !war.IsEventGroup || war.DateText != "May 1, 1200" || eventTitles(war.Children) != tt.war {
			t.Errorf("%q: war = %+v, want a dated group holding %s", tt.order, war, tt.war)
		}
		for _, child := range war.Children {
			if child.Title == "Siege" && eventTitles(child.Children) != "Breach" {
				t.Errorf("%q: siege children = %s, want Breach", tt.order, eventTitles(child.Children))
			}
		}
	}
}

// Paging counts top-level events only: nested events come with their group.
func TestChronologyEvent_PagingCountsTopLevelOnly(t *testing.T) {
	f := newChronologyFixture(t)
	chronologyID := f.addChronology(t, f.member, "", "")
	group := f.createEvent(t, chronologyID, f.member, eventGroup("Age", 1000))
	for i := 0; i < 5; i++ {
		f.createEvent(t, chronologyID, f.member, nestedIn(manualEvent(fmt.Sprintf("Inner %d", i), 1001+i), group))
	}
	for i := 0; i < 19; i++ {
		f.createEvent(t, chronologyID, f.member, manualEvent(fmt.Sprintf("Top %d", i), 1100+i))
	}

	page := f.timeline(t, chronologyID, 0, "")
	if len(page.Events) != 20 || page.HasMore {
		t.Fatalf("got %d top-level events (has_more %v), want 20 and no more", len(page.Events), page.HasMore)
	}
	if last := page.Events[19]; last.Title != "Age" || len(last.Children) != 5 {
		t.Errorf("last event = %s with %d children, want Age with 5", last.Title, len(last.Children))
	}
}

func TestChronologyEvent_NestingRules(t *testing.T) {
	tests := []struct {
		name string
		body func(f *chronologyFixture, tr chronologyTree) map[string]interface{}
		want int
		text string
	}{
		{"parent is not a group", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			return nestedIn(manualEvent("Aside", 1300), tr.skirmish)
		}, http.StatusBadRequest, "not an event group"},
		{"parent in another chronology", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			other := f.addChronology(t, f.member, "", "")
			group := f.createEvent(t, other, f.member, eventGroup("Elsewhere", 1300))
			return nestedIn(manualEvent("Aside", 1300), group)
		}, http.StatusBadRequest, "parent group does not exist"},
		{"unknown parent", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			return nestedIn(manualEvent("Aside", 1300), 99999)
		}, http.StatusBadRequest, "parent group does not exist"},
		{"group at the deepest level", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			return nestedIn(eventGroup("Too deep", 1300), tr.siege)
		}, http.StatusBadRequest, "three levels"},
		{"event at the deepest level", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			return nestedIn(manualEvent("Sally", 1300), tr.siege)
		}, http.StatusOK, ""},
		{"group without a start date", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			return map[string]interface{}{"title": "Undated", "is_event_group": true}
		}, http.StatusBadRequest, "event date"},
		{"group linked to a scene", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			episodeID := f.addEpisodeIn(t, f.subA, "Scene", f.gregorian, "May 1, 1300", 1, "Summary")
			return map[string]interface{}{"episode_id": episodeID, "is_event_group": true}
		}, http.StatusBadRequest, "cannot be linked to a scene"},
		{"scene inside a group, readable subforum", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			episodeID := f.addEpisodeIn(t, f.subA, "Scene", f.gregorian, "May 1, 1300", 1, "Summary")
			return nestedIn(map[string]interface{}{"episode_id": episodeID}, tr.war)
		}, http.StatusOK, ""},
		{"scene inside a group, subforum without permission", func(f *chronologyFixture, tr chronologyTree) map[string]interface{} {
			episodeID := f.addEpisodeIn(t, f.subB, "Scene", f.gregorian, "May 1, 1300", 1, "Summary")
			return nestedIn(map[string]interface{}{"episode_id": episodeID}, tr.war)
		}, http.StatusForbidden, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			tr := f.addChronologyTree(t)
			w := f.do(t, "POST", fmt.Sprintf("/chronology/%d/event/create", tr.chronology), f.member, tt.body(f, tr))
			expectStatus(t, w, tt.want)
			if !strings.Contains(w.Body.String(), tt.text) {
				t.Errorf("body = %s, want it to contain %q", w.Body.String(), tt.text)
			}
		})
	}
}

func TestChronologyEvent_MoveBetweenGroups(t *testing.T) {
	f := newChronologyFixture(t)
	tr := f.addChronologyTree(t)
	// update returns "<status> <body>".
	update := func(eventID int, body map[string]interface{}) string {
		w := f.do(t, "POST", fmt.Sprintf("/chronology-event/update/%d", eventID), f.member, body)
		return fmt.Sprintf("%d %s", w.Code, w.Body.String())
	}

	// Into itself or into its own nested group: refused.
	if got := update(tr.war, nestedIn(eventGroup("War", 1200), tr.war)); !strings.HasPrefix(got, "400") {
		t.Errorf("moving a group into itself: %s, want 400", got)
	}
	if got := update(tr.war, nestedIn(eventGroup("War", 1200), tr.siege)); !strings.HasPrefix(got, "400") {
		t.Errorf("moving a group into its own nested group: %s, want 400", got)
	}
	// A group with events inside must stay a group.
	if got := update(tr.siege, nestedIn(manualEvent("Siege", 1202), tr.war)); !strings.HasPrefix(got, "409") {
		t.Errorf("turning a group with events into an event: %s, want 409", got)
	}

	// Siege to the top level: it and its events move up a level.
	if got := update(tr.siege, eventGroup("Siege", 1202)); !strings.HasPrefix(got, "200") {
		t.Fatalf("moving siege to the top: %s", got)
	}
	if f.eventLevel(t, tr.siege) != 0 || f.eventLevel(t, tr.breach) != 1 {
		t.Errorf("levels after moving up = %d/%d, want 0/1", f.eventLevel(t, tr.siege), f.eventLevel(t, tr.breach))
	}
	events := f.timeline(t, tr.chronology, 0, "?order=asc").Events
	if eventTitles(events) != "Founding,War,Siege" {
		t.Errorf("top level after the move = %s", eventTitles(events))
	}

	// And back down into War: levels follow.
	if got := update(tr.siege, nestedIn(eventGroup("Siege", 1202), tr.war)); !strings.HasPrefix(got, "200") {
		t.Fatalf("moving siege back into war: %s", got)
	}
	if f.eventLevel(t, tr.siege) != 1 || f.eventLevel(t, tr.breach) != 2 {
		t.Errorf("levels after moving down = %d/%d, want 1/2", f.eventLevel(t, tr.siege), f.eventLevel(t, tr.breach))
	}

	// A group holding a group cannot go one level down: its events would sit at level 3.
	outer := f.createEvent(t, tr.chronology, f.member, eventGroup("Era", 1000))
	if got := update(tr.war, nestedIn(eventGroup("War", 1200), outer)); !strings.HasPrefix(got, "400") {
		t.Errorf("moving a two-level group into a group: %s, want 400", got)
	}
}

func TestChronologyEvent_DeleteGroupRemovesNestedEvents(t *testing.T) {
	f := newChronologyFixture(t)
	hero, _ := f.addCharacter(t, f.subA, f.member, "Hero")
	tr := f.addChronologyTree(t)
	withHero := nestedIn(manualEvent("Duel", 1204), tr.siege)
	withHero["character_ids"] = []int{hero}
	duel := f.createEvent(t, tr.chronology, f.member, withHero)

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/chronology-event/delete/%d", tr.war), f.member, nil), http.StatusOK)

	if n := f.count(t, "SELECT COUNT(*) FROM chronology_events WHERE chronology_id = ?", tr.chronology); n != 1 {
		t.Errorf("%d events left, want only Founding", n)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM chronology_event_characters WHERE event_id = ?", duel); n != 0 {
		t.Errorf("%d character rows left for a deleted nested event", n)
	}
}

func TestChronologyEvent_DescriptionOverride(t *testing.T) {
	f := newChronologyFixture(t)
	chronologyID := f.addChronology(t, f.member, "ep_date", "ep_summary")
	episodeID := f.addEpisodeIn(t, f.subA, "Scene", f.gregorian, "May 1, 1200", 1, "Scene summary")

	w := f.do(t, "POST", fmt.Sprintf("/chronology/%d/event/create", chronologyID), f.member,
		map[string]interface{}{"episode_id": episodeID, "override_description": true})
	expectStatus(t, w, http.StatusBadRequest)

	eventID := f.createEvent(t, chronologyID, f.member,
		map[string]interface{}{"episode_id": episodeID, "override_description": true, "description": "[b]Ours[/b]"})
	got := f.timeline(t, chronologyID, 0, "").Events[0]
	if !got.OverrideDescription || got.DescriptionFromEpisode || !strings.Contains(got.DescriptionHtml, "<b>Ours</b>") {
		t.Errorf("overridden event = %+v, want its own description", got)
	}
	if !got.DateFromEpisode {
		t.Errorf("the date should still come from the scene")
	}

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/chronology-event/update/%d", eventID), f.member,
		map[string]interface{}{"episode_id": episodeID, "description": "Ours"}), http.StatusOK)
	got = f.timeline(t, chronologyID, 0, "").Events[0]
	if got.OverrideDescription || !strings.Contains(got.DescriptionHtml, "Scene summary") {
		t.Errorf("event without override = %+v, want the scene's description", got)
	}

	// A manual event never stores the flag.
	manual := manualEvent("Battle", 1300)
	manual["override_description"] = true
	manualID := f.createEvent(t, chronologyID, f.member, manual)
	if n := f.count(t, "SELECT override_description FROM chronology_events WHERE id = ?", manualID); n != 0 {
		t.Errorf("manual event stored override_description = %d, want 0", n)
	}
}

// A scene inside a group is hidden from viewers who cannot read its subforum, like a top-level one.
func TestChronologyEvent_NestedSceneVisibility(t *testing.T) {
	f := newChronologyFixture(t)
	chronologyID := f.addChronology(t, f.admin, "ep_date", "ep_summary")
	group := f.createEvent(t, chronologyID, f.admin, eventGroup("War", 1200))
	open := f.addEpisodeIn(t, f.subA, "Open scene", f.gregorian, "May 1, 1201", 1, "Summary")
	hidden := f.addEpisodeIn(t, f.subB, "Hidden scene", f.gregorian, "May 1, 1202", 2, "Summary")
	f.createEvent(t, chronologyID, f.admin, nestedIn(map[string]interface{}{"episode_id": open}, group))
	f.createEvent(t, chronologyID, f.admin, nestedIn(map[string]interface{}{"episode_id": hidden}, group))

	tests := []struct {
		name string
		user int
		want string
	}{
		{"member without access to the hidden subforum", f.member, "Open scene"},
		{"guest", 0, "Open scene"},
		{"admin with access to both", f.admin, "Open scene,Hidden scene"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := f.timeline(t, chronologyID, tt.user, "?order=asc").Events
			if len(events) != 1 || eventTitles(events[0].Children) != tt.want {
				t.Errorf("group children = %s, want %s", eventTitles(events[0].Children), tt.want)
			}
		})
	}
}

func TestGetChronologyEventGroups(t *testing.T) {
	tests := []struct {
		name string
		user func(f *chronologyFixture) int
		want int
	}{
		{"unauthenticated", func(f *chronologyFixture) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(f *chronologyFixture) int { return f.noRole }, http.StatusForbidden},
		{"member who cannot edit the chronology", func(f *chronologyFixture) int { return f.addUser(t, "other", roleUser) }, http.StatusForbidden},
		{"owner", func(f *chronologyFixture) int { return f.member }, http.StatusOK},
		{"admin with edit on all chronologies", func(f *chronologyFixture) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			tr := f.addChronologyTree(t)
			later := f.createEvent(t, tr.chronology, f.member, eventGroup("Peace", 1300))

			w := f.do(t, "GET", fmt.Sprintf("/chronology/%d/event-groups", tr.chronology), tt.user(f), nil)
			expectStatus(t, w, tt.want)
			if tt.want != http.StatusOK {
				return
			}
			var res struct {
				Groups []Entities.ChronologyEventGroup `json:"groups"`
			}
			decodeBody(t, w, &res)
			want := []Entities.ChronologyEventGroup{
				{Id: int64(tr.war), Title: "War", Level: 0},
				{Id: int64(tr.siege), Title: "Siege", Level: 1},
				{Id: int64(later), Title: "Peace", Level: 0},
			}
			if len(res.Groups) != len(want) {
				t.Fatalf("groups = %+v, want %d groups", res.Groups, len(want))
			}
			for i, g := range res.Groups {
				if g.Id != want[i].Id || g.Title != want[i].Title || g.Level != want[i].Level {
					t.Errorf("group %d = %+v, want %+v", i, g, want[i])
				}
			}
		})
	}
}
