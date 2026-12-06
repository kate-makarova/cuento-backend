package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type chronologyFixture struct {
	*fixture
	gregorian, dragonAge int
}

// newChronologyFixture adds an episode template with a free-format date field (ep_date), a
// text field (ep_summary) and a string field (ep_tagline).
func newChronologyFixture(t *testing.T) *chronologyFixture {
	t.Helper()
	f := &chronologyFixture{fixture: newFixture(t)}
	raw, err := json.Marshal(map[string]interface{}{"fields": chronologyTestTemplate, "blocks": []string{}, "block_settings": []string{}})
	if err != nil {
		t.Fatalf("encoding template: %v", err)
	}
	f.exec(t, "INSERT INTO custom_field_config (entity_type, config) VALUES ('episode', ?) ON DUPLICATE KEY UPDATE config = VALUES(config)", string(raw))
	if err := Entities.UpdateFlattenedTable(Entities.CustomFieldEntity{FieldConfig: chronologyTestTemplate}, "episode", f.db); err != nil {
		t.Fatalf("creating episode fields: %v", err)
	}
	f.gregorian = f.count(t, "SELECT id FROM free_format_date_settings WHERE name = 'Gregorian Calendar'")
	f.dragonAge = f.count(t, "SELECT id FROM free_format_date_settings WHERE name = 'Dragon Age'")
	return f
}

func (f *chronologyFixture) addChronology(t *testing.T, ownerID int, dateField, descriptionField string) int {
	t.Helper()
	return f.insert(t, `INSERT INTO chronologies (title, free_format_date_id, episode_date_field, episode_description_field, created_by)
		VALUES ('History', ?, NULLIF(?, ''), NULLIF(?, ''), ?)`, f.gregorian, dateField, descriptionField, ownerID)
}

// addEpisodeIn creates an episode in a subforum with the given header values. sort is the
// episode date's sort value; calendarID 0 leaves the date empty.
func (f *chronologyFixture) addEpisodeIn(t *testing.T, subforumID int, name string, calendarID int, dateText string, sort int64, summary string, characterIDs ...int) int {
	t.Helper()
	topicID := f.addTopic(t, subforumID, f.member, Entities.EpisodeTopic, name)
	episodeID := f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, ?)", topicID, name)
	for _, id := range characterIDs {
		f.exec(t, "INSERT INTO episode_character (episode_id, character_id) VALUES (?, ?)", episodeID, id)
	}
	var date interface{}
	var dateSort interface{}
	if calendarID != 0 {
		raw, _ := json.Marshal(map[string]interface{}{"free_format_date_id": calendarID, "formatted_string": dateText, "format_string": dateText, "placeholders": map[string]interface{}{}})
		date, dateSort = string(raw), sort
	}
	f.exec(t, "INSERT INTO episode_flattened (entity_id, ep_date, ep_date_sort, ep_summary) VALUES (?, ?, ?, NULLIF(?, ''))", episodeID, date, dateSort, summary)
	return episodeID
}

func (f *chronologyFixture) createEvent(t *testing.T, chronologyID, userID int, body map[string]interface{}) int {
	t.Helper()
	w := f.do(t, "POST", fmt.Sprintf("/chronology/%d/event/create", chronologyID), userID, body)
	if w.Code != http.StatusOK {
		t.Fatalf("creating event: status %d, body %s", w.Code, w.Body.String())
	}
	var res struct {
		Id int `json:"id"`
	}
	decodeBody(t, w, &res)
	return res.Id
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder, v interface{}) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("decoding %s: %v", w.Body.String(), err)
	}
}

type timelinePage struct {
	Events  []Entities.ChronologyEvent `json:"events"`
	HasMore bool                       `json:"has_more"`
}

func (f *chronologyFixture) timeline(t *testing.T, chronologyID, userID int, query string) timelinePage {
	t.Helper()
	w := f.do(t, "GET", fmt.Sprintf("/chronology/%d/events%s", chronologyID, query), userID, nil)
	expectStatus(t, w, http.StatusOK)
	var page timelinePage
	decodeBody(t, w, &page)
	return page
}

func eventTitles(events []Entities.ChronologyEvent) string {
	titles := make([]string, len(events))
	for i, ev := range events {
		titles[i] = ev.Title
	}
	return strings.Join(titles, ",")
}

func manualEvent(title string, year int) map[string]interface{} {
	return map[string]interface{}{"title": title, "date": gregorianDate(year, "May", 1), "description": "About " + title}
}

func TestCanEditChronology(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *chronologyFixture) (userID, ownerID int)
		want  bool
	}{
		{"guest", func(f *chronologyFixture) (int, int) { return 0, f.member }, false},
		{"owner with edit_own_chronology", func(f *chronologyFixture) (int, int) { return f.member, f.member }, true},
		{"owner whose role lacks edit_own_chronology", func(f *chronologyFixture) (int, int) { return f.guestUser, f.guestUser }, false},
		{"another member without edit_others_chronology", func(f *chronologyFixture) (int, int) { return f.member, f.admin }, false},
		{"admin on another user's chronology", func(f *chronologyFixture) (int, int) { return f.admin, f.member }, true},
		{"member whose role was granted edit_others_chronology", func(f *chronologyFixture) (int, int) {
			f.grantBackendPermission(t, roleUser, "edit_others_chronology")
			return f.member, f.admin
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			userID, ownerID := tt.setup(f)
			got, err := Services.CanEditChronology(userID, ownerID, f.db)
			if err != nil {
				t.Fatalf("CanEditChronology: %v", err)
			}
			if got != tt.want {
				t.Errorf("CanEditChronology() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCreateChronology_Access(t *testing.T) {
	tests := []struct {
		name string
		user func(f *chronologyFixture) int
		want int
	}{
		{"unauthenticated", func(f *chronologyFixture) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(f *chronologyFixture) int { return f.noRole }, http.StatusForbidden},
		{"guest role", func(f *chronologyFixture) int { return f.guestUser }, http.StatusForbidden},
		{"member whose role lost create_chronology", func(f *chronologyFixture) int {
			f.exec(t, "DELETE FROM role_permission WHERE role_id = ? AND permission = 'create_chronology'", roleUser)
			return f.member
		}, http.StatusForbidden},
		{"member", func(f *chronologyFixture) int { return f.member }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			userID := tt.user(f)
			w := f.do(t, "POST", "/chronology/create", userID, map[string]interface{}{"title": " Ages ", "free_format_date_id": f.gregorian, "episode_date_field": "ep_date"})
			expectStatus(t, w, tt.want)
			saved := f.count(t, "SELECT COUNT(*) FROM chronologies WHERE title = 'Ages' AND created_by = ? AND episode_date_field = 'ep_date'", userID)
			if wantSaved := tt.want == http.StatusOK; (saved == 1) != wantSaved {
				t.Errorf("chronology saved = %v, want %v", saved == 1, wantSaved)
			}
		})
	}
}

func TestCreateChronology_Validation(t *testing.T) {
	tests := []struct {
		name string
		body func(f *chronologyFixture) map[string]interface{}
		want int
		text string
	}{
		{"unknown calendar", func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"title": "Ages", "free_format_date_id": 99999}
		}, http.StatusBadRequest, "calendar does not exist"},
		{"unknown faction", func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"title": "Ages", "free_format_date_id": f.gregorian, "faction_id": 99999}
		}, http.StatusBadRequest, "Faction not found"},
		{"date field that is not a date", func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"title": "Ages", "free_format_date_id": f.gregorian, "episode_date_field": "ep_summary"}
		}, http.StatusBadRequest, "scene date field"},
		{"empty title", func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"title": "", "free_format_date_id": f.gregorian}
		}, http.StatusBadRequest, "1 to 255"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			w := f.do(t, "POST", "/chronology/create", f.member, tt.body(f))
			expectStatus(t, w, tt.want)
			if !strings.Contains(w.Body.String(), tt.text) {
				t.Errorf("body = %s, want it to contain %q", w.Body.String(), tt.text)
			}
		})
	}
}

// Every endpoint that changes a chronology or its events goes through the same own/others check.
func TestChronologyWriteEndpoints_Access(t *testing.T) {
	type request struct {
		path string
		body map[string]interface{}
	}
	endpoints := map[string]func(f *chronologyFixture, chronologyID, eventID int) request{
		"update chronology": func(f *chronologyFixture, chronologyID, _ int) request {
			return request{fmt.Sprintf("/chronology/update/%d", chronologyID), map[string]interface{}{"title": "Renamed", "free_format_date_id": f.gregorian}}
		},
		"delete chronology": func(_ *chronologyFixture, chronologyID, _ int) request {
			return request{fmt.Sprintf("/chronology/delete/%d", chronologyID), nil}
		},
		"create event": func(_ *chronologyFixture, chronologyID, _ int) request {
			return request{fmt.Sprintf("/chronology/%d/event/create", chronologyID), manualEvent("New", 1300)}
		},
		"update event": func(_ *chronologyFixture, _, eventID int) request {
			return request{fmt.Sprintf("/chronology-event/update/%d", eventID), manualEvent("Changed", 1300)}
		},
		"delete event": func(_ *chronologyFixture, _, eventID int) request {
			return request{fmt.Sprintf("/chronology-event/delete/%d", eventID), nil}
		},
	}
	users := []struct {
		name string
		user func(f *chronologyFixture) int
		want int
	}{
		{"unauthenticated", func(f *chronologyFixture) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(f *chronologyFixture) int { return f.noRole }, http.StatusForbidden},
		{"another member", func(f *chronologyFixture) int { return f.addUser(t, "other", roleUser) }, http.StatusForbidden},
		{"owner whose role lost edit_own_chronology", func(f *chronologyFixture) int {
			f.exec(t, "DELETE FROM role_permission WHERE role_id = ? AND permission = 'edit_own_chronology'", roleUser)
			return f.member
		}, http.StatusForbidden},
		{"owner", func(f *chronologyFixture) int { return f.member }, http.StatusOK},
		{"admin", func(f *chronologyFixture) int { return f.admin }, http.StatusOK},
	}
	for endpoint, build := range endpoints {
		for _, u := range users {
			t.Run(endpoint+"/"+u.name, func(t *testing.T) {
				f := newChronologyFixture(t)
				chronologyID := f.addChronology(t, f.member, "", "")
				eventID := f.createEvent(t, chronologyID, f.member, manualEvent("Old", 1200))
				req := build(f, chronologyID, eventID)
				w := f.do(t, "POST", req.path, u.user(f), req.body)
				expectStatus(t, w, u.want)
			})
		}
	}
}

func TestUpdateChronology_CalendarLockedByEvents(t *testing.T) {
	f := newChronologyFixture(t)
	empty := f.addChronology(t, f.member, "", "")
	withEvents := f.addChronology(t, f.member, "", "")
	f.createEvent(t, withEvents, f.member, manualEvent("Old", 1200))

	body := map[string]interface{}{"title": "History", "free_format_date_id": f.dragonAge}
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/chronology/update/%d", empty), f.member, body), http.StatusOK)
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/chronology/update/%d", withEvents), f.member, body), http.StatusConflict)

	body["free_format_date_id"] = f.gregorian
	body["title"] = "Same calendar"
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/chronology/update/%d", withEvents), f.member, body), http.StatusOK)
}

func TestDeleteChronology_RemovesEvents(t *testing.T) {
	f := newChronologyFixture(t)
	characterID, _ := f.addCharacter(t, f.subA, f.member, "Hero")
	chronologyID := f.addChronology(t, f.member, "", "")
	ev := manualEvent("Old", 1200)
	ev["character_ids"] = []int{characterID}
	f.createEvent(t, chronologyID, f.member, ev)

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/chronology/delete/%d", chronologyID), f.member, nil), http.StatusOK)
	if n := f.count(t, "SELECT COUNT(*) FROM chronology_events") + f.count(t, "SELECT COUNT(*) FROM chronology_event_characters"); n != 0 {
		t.Errorf("%d event rows left after deleting the chronology", n)
	}
}

func TestChronologyEvent_ManualCreateAndUpdate(t *testing.T) {
	f := newChronologyFixture(t)
	hero, _ := f.addCharacter(t, f.subA, f.member, "Hero")
	villain, _ := f.addCharacter(t, f.subA, f.member, "Villain")
	chronologyID := f.addChronology(t, f.member, "", "")

	ev := manualEvent("Battle", 1200)
	ev["character_ids"] = []int{hero, villain, hero}
	ev["description"] = "[b]Big[/b] fight"
	eventID := f.createEvent(t, chronologyID, f.member, ev)

	var calendarID int
	if err := f.db.QueryRow("SELECT JSON_VALUE(date, '$.free_format_date_id') FROM chronology_events WHERE id = ?", eventID).Scan(&calendarID); err != nil {
		t.Fatalf("reading date: %v", err)
	}
	if calendarID != f.gregorian {
		t.Errorf("stored calendar = %d, want the chronology's %d", calendarID, f.gregorian)
	}

	page := f.timeline(t, chronologyID, 0, "")
	if len(page.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(page.Events))
	}
	got := page.Events[0]
	if got.Title != "Battle" || got.DateText != "May 1, 1200" || !strings.Contains(got.DescriptionHtml, "<b>Big</b>") || len(got.Characters) != 2 {
		t.Errorf("event = %+v, want title, date text, BBCode description and 2 characters", got)
	}

	update := manualEvent("Battle of the Pass", 1201)
	update["character_ids"] = []int{villain}
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/chronology-event/update/%d", eventID), f.member, update), http.StatusOK)
	got = f.timeline(t, chronologyID, 0, "").Events[0]
	if got.Title != "Battle of the Pass" || got.DateText != "May 1, 1201" || len(got.Characters) != 1 || got.Characters[0].Name != "Villain" {
		t.Errorf("updated event = %+v", got)
	}
}

func TestChronologyEvent_Validation(t *testing.T) {
	tests := []struct {
		name string
		body func(f *chronologyFixture, linkedEpisode int) map[string]interface{}
		want int
		text string
	}{
		{"manual without a date", func(f *chronologyFixture, _ int) map[string]interface{} {
			return map[string]interface{}{"title": "Battle", "description": "x"}
		}, http.StatusBadRequest, "event date"},
		{"manual without a description", func(f *chronologyFixture, _ int) map[string]interface{} {
			return map[string]interface{}{"title": "Battle", "date": gregorianDate(1200, "May", 1)}
		}, http.StatusBadRequest, "event description"},
		{"unknown character", func(f *chronologyFixture, _ int) map[string]interface{} {
			ev := manualEvent("Battle", 1200)
			ev["character_ids"] = []int{99999}
			return ev
		}, http.StatusBadRequest, "characters does not exist"},
		{"unknown episode", func(f *chronologyFixture, _ int) map[string]interface{} {
			return map[string]interface{}{"episode_id": 99999}
		}, http.StatusBadRequest, "Scene not found"},
		{"episode already linked", func(f *chronologyFixture, linkedEpisode int) map[string]interface{} {
			return map[string]interface{}{"episode_id": linkedEpisode}
		}, http.StatusConflict, "already in the chronology"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			chronologyID := f.addChronology(t, f.member, "ep_date", "ep_summary")
			linked := f.addEpisodeIn(t, f.subA, "Linked", f.gregorian, "May 1, 1200", 100, "Summary")
			f.createEvent(t, chronologyID, f.member, map[string]interface{}{"episode_id": linked})

			w := f.do(t, "POST", fmt.Sprintf("/chronology/%d/event/create", chronologyID), f.member, tt.body(f, linked))
			expectStatus(t, w, tt.want)
			if !strings.Contains(w.Body.String(), tt.text) {
				t.Errorf("body = %s, want it to contain %q", w.Body.String(), tt.text)
			}
		})
	}
}

// Linking an episode needs both layers: the endpoint role and subforum_read on the episode's subforum.
func TestChronologyEvent_LinkEpisodeSubforumAccess(t *testing.T) {
	tests := []struct {
		name     string
		user     func(f *chronologyFixture) int
		subforum func(f *chronologyFixture) int
		want     int
	}{
		{"role and subforum permission", func(f *chronologyFixture) int { return f.member }, func(f *chronologyFixture) int { return f.subA }, http.StatusOK},
		{"role but no subforum permission", func(f *chronologyFixture) int { return f.member }, func(f *chronologyFixture) int { return f.subB }, http.StatusForbidden},
		{"subforum permission but not the role", func(f *chronologyFixture) int { return f.guestUser }, func(f *chronologyFixture) int { return f.subA }, http.StatusForbidden},
		{"private subforum the user is not listed in", func(f *chronologyFixture) int { return f.member }, func(f *chronologyFixture) int { return f.subPrivate }, http.StatusForbidden},
		{"admin with permission on the episode's subforum", func(f *chronologyFixture) int { return f.admin }, func(f *chronologyFixture) int { return f.subB }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			userID := tt.user(f)
			// The guest role cannot edit chronologies at all, so its case is checked on its own chronology:
			// it must fail at the endpoint layer, not at the subforum check.
			chronologyID := f.addChronology(t, userID, "ep_date", "ep_summary")
			episodeID := f.addEpisodeIn(t, tt.subforum(f), "Scene", f.gregorian, "May 1, 1200", 100, "Summary")
			w := f.do(t, "POST", fmt.Sprintf("/chronology/%d/event/create", chronologyID), userID, map[string]interface{}{"episode_id": episodeID})
			expectStatus(t, w, tt.want)
		})
	}
}

func TestChronologyEvent_LinkedEpisodeValues(t *testing.T) {
	f := newChronologyFixture(t)
	hero, _ := f.addCharacter(t, f.subA, f.member, "Hero")
	mapped := f.addChronology(t, f.member, "ep_date", "ep_summary")

	sameCalendar := f.addEpisodeIn(t, f.subA, "Same calendar", f.gregorian, "June 2, 1500", 100, "[i]Summary[/i]", hero)
	f.createEvent(t, mapped, f.member, map[string]interface{}{"episode_id": sameCalendar, "title": "ignored", "character_ids": []int{}})

	otherCalendar := f.addEpisodeIn(t, f.subA, "Other calendar", f.dragonAge, "9:30 Dragon", 100, "Summary")
	w := f.do(t, "POST", fmt.Sprintf("/chronology/%d/event/create", mapped), f.member, map[string]interface{}{"episode_id": otherCalendar})
	expectStatus(t, w, http.StatusBadRequest)
	f.createEvent(t, mapped, f.member, map[string]interface{}{"episode_id": otherCalendar, "date": gregorianDate(1400, "May", 1)})

	// Ascending: the episode's own sort value (100) is far below the manual date of year 1400.
	events := f.timeline(t, mapped, f.member, "?order=asc").Events
	if eventTitles(events) != "Same calendar,Other calendar" {
		t.Fatalf("titles = %s, want the episode names in date order", eventTitles(events))
	}
	same, other := events[0], events[1]
	if !same.DateFromEpisode || same.DateText != "June 2, 1500" || !same.DescriptionFromEpisode || !strings.Contains(same.DescriptionHtml, "<i>Summary</i>") {
		t.Errorf("same-calendar event = %+v, want the episode's date and description", same)
	}
	if len(same.Characters) != 1 || same.Characters[0].Name != "Hero" || same.TopicId == nil {
		t.Errorf("same-calendar event characters/topic = %+v / %v, want the episode's", same.Characters, same.TopicId)
	}
	if other.DateFromEpisode || other.DateText != "May 1, 1400" {
		t.Errorf("other-calendar event = %+v, want the manual date", other)
	}

	// A string description field is escaped, not parsed.
	stringDesc := f.addChronology(t, f.member, "", "ep_tagline")
	tagged := f.addEpisodeIn(t, f.subA, "Tagged", 0, "", 0, "")
	f.exec(t, "UPDATE episode_flattened SET ep_tagline = '<b>bold</b>' WHERE entity_id = ?", tagged)
	f.createEvent(t, stringDesc, f.member, map[string]interface{}{"episode_id": tagged, "date": gregorianDate(1400, "May", 1)})
	if got := f.timeline(t, stringDesc, f.member, "").Events[0].DescriptionHtml; got != "&lt;b&gt;bold&lt;/b&gt;" {
		t.Errorf("string description = %q, want it escaped", got)
	}
}

func TestChronologyTimeline_OrderAndPaging(t *testing.T) {
	f := newChronologyFixture(t)
	chronologyID := f.addChronology(t, f.member, "ep_date", "ep_summary")
	f.createEvent(t, chronologyID, f.member, manualEvent("Early", 1000))
	f.createEvent(t, chronologyID, f.member, manualEvent("Late", 3000))

	// The episode's date sorts between the two manual ones.
	var early, late int64
	if err := f.db.QueryRow("SELECT MIN(date_sort), MAX(date_sort) FROM chronology_events").Scan(&early, &late); err != nil {
		t.Fatalf("reading sort values: %v", err)
	}
	middle := f.addEpisodeIn(t, f.subA, "Middle", f.gregorian, "May 1, 2000", (early+late)/2, "Summary")
	f.createEvent(t, chronologyID, f.member, map[string]interface{}{"episode_id": middle})

	// An event whose date is gone sorts last in both directions.
	undated := f.addEpisodeIn(t, f.subA, "Undated", 0, "", 0, "Summary")
	f.exec(t, "INSERT INTO chronology_events (chronology_id, episode_id, created_by) VALUES (?, ?, ?)", chronologyID, undated, f.member)

	if got := eventTitles(f.timeline(t, chronologyID, f.member, "").Events); got != "Late,Middle,Early,Undated" {
		t.Errorf("default order = %s, want newest first", got)
	}
	if got := eventTitles(f.timeline(t, chronologyID, f.member, "?order=asc").Events); got != "Early,Middle,Late,Undated" {
		t.Errorf("ascending order = %s, want oldest first", got)
	}

	paged := f.addChronology(t, f.member, "", "")
	for i := 0; i < 23; i++ {
		f.createEvent(t, paged, f.member, manualEvent(fmt.Sprintf("E%02d", i), 1000+i))
	}
	first := f.timeline(t, paged, 0, "?order=asc")
	second := f.timeline(t, paged, 0, "?order=asc&page=2")
	if len(first.Events) != 20 || !first.HasMore || len(second.Events) != 3 || second.HasMore {
		t.Errorf("pages = %d (more %v), %d (more %v); want 20 (more), 3 (no more)", len(first.Events), first.HasMore, len(second.Events), second.HasMore)
	}
	if first.Events[0].Title != "E00" || second.Events[2].Title != "E22" {
		t.Errorf("paging order = %s | %s", eventTitles(first.Events), eventTitles(second.Events))
	}
}

// The timeline leaves out events whose episode the viewer cannot read, and deleted episodes.
func TestChronologyTimeline_SubforumVisibility(t *testing.T) {
	f := newChronologyFixture(t)
	chronologyID := f.addChronology(t, f.admin, "ep_date", "ep_summary")
	f.createEvent(t, chronologyID, f.admin, manualEvent("Manual", 1000))
	// Episode sort values 1-3 sort below the manual event's year 1000.
	inA := f.addEpisodeIn(t, f.subA, "In A", f.gregorian, "May 1, 1100", 1, "Summary")
	inB := f.addEpisodeIn(t, f.subB, "In B", f.gregorian, "May 1, 1200", 2, "Summary")
	deleted := f.addEpisodeIn(t, f.subA, "Deleted", f.gregorian, "May 1, 1300", 3, "Summary")
	for _, ep := range []int{inA, inB, deleted} {
		f.createEvent(t, chronologyID, f.admin, map[string]interface{}{"episode_id": ep})
	}
	f.exec(t, "UPDATE topics t JOIN episode_base eb ON eb.topic_id = t.id SET t.status = ? WHERE eb.id = ?", Entities.DeletedTopic, deleted)

	tests := []struct {
		name string
		user func() int
		want string
	}{
		{"guest sees subforum A (guest role holds its permissions)", func() int { return 0 }, "Manual,In A"},
		{"member sees subforum A only", func() int { return f.member }, "Manual,In A"},
		{"admin sees both", func() int { return f.admin }, "Manual,In B,In A"},
		{"user without a role counts as a guest", func() int { return f.noRole }, "Manual,In A"},
		{"guest after losing subforum A", func() int {
			f.exec(t, "DELETE FROM role_permission WHERE role_id = ? AND type = 1", roleGuest)
			return 0
		}, "Manual"},
	}
	f.exec(t, "DELETE FROM role_permission WHERE role_id = ? AND type = 1", roleGuest)
	f.grantSubforum(t, roleGuest, f.subA, "subforum_read")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := eventTitles(f.timeline(t, chronologyID, tt.user(), "").Events); got != tt.want {
				t.Errorf("titles = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestGetChronology_CanEdit(t *testing.T) {
	f := newChronologyFixture(t)
	chronologyID := f.addChronology(t, f.member, "", "")
	tests := []struct {
		name string
		user int
		want bool
	}{
		{"guest", 0, false},
		{"owner", f.member, true},
		{"admin", f.admin, true},
		{"another member", f.addUser(t, "other", roleUser), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", fmt.Sprintf("/chronology/%d", chronologyID), tt.user, nil)
			expectStatus(t, w, http.StatusOK)
			var ch Entities.Chronology
			decodeBody(t, w, &ch)
			if ch.CanEdit != tt.want || ch.Title != "History" {
				t.Errorf("chronology = %+v, want can_edit %v", ch, tt.want)
			}
		})
	}
	expectStatus(t, f.do(t, "GET", "/chronology/99999", 0, nil), http.StatusNotFound)
}

func TestListChronologies_ByFaction(t *testing.T) {
	f := newChronologyFixture(t)
	factionID := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('House', 0, true, 0)")
	f.exec(t, "INSERT INTO chronologies (title, faction_id, free_format_date_id, created_by) VALUES ('B house', ?, ?, ?), ('A house', ?, ?, ?)",
		factionID, f.gregorian, f.member, factionID, f.gregorian, f.member)
	f.addChronology(t, f.member, "", "")

	var res struct {
		Chronologies []Entities.ChronologyListItem `json:"chronologies"`
		HasMore      bool                          `json:"has_more"`
		CanCreate    bool                          `json:"can_create"`
	}
	w := f.do(t, "GET", fmt.Sprintf("/chronologies?faction_id=%d", factionID), f.member, nil)
	expectStatus(t, w, http.StatusOK)
	decodeBody(t, w, &res)
	if len(res.Chronologies) != 2 || res.Chronologies[0].Title != "A house" || *res.Chronologies[0].FactionName != "House" || !res.CanCreate {
		t.Errorf("response = %+v, want the faction's two chronologies by title and can_create", res)
	}

	w = f.do(t, "GET", "/chronologies", 0, nil)
	expectStatus(t, w, http.StatusOK)
	decodeBody(t, w, &res)
	if len(res.Chronologies) != 3 || res.CanCreate {
		t.Errorf("guest response = %+v, want all three and no can_create", res)
	}
}

func TestGetFactionPage(t *testing.T) {
	f := newChronologyFixture(t)
	parent := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('Realm', 0, true, 0)")
	active := f.insert(t, "INSERT INTO factions (name, parent_id, level, description, show_on_profile, faction_status) VALUES ('House', ?, 1, '[b]Proud[/b]', true, 0)", parent)
	pending := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('Upstarts', 0, true, 2)")

	tests := []struct {
		name          string
		faction       int
		user          int
		want          int
		wantCanCreate bool
	}{
		{"active faction, guest", active, 0, http.StatusOK, false},
		{"active faction, member", active, f.member, http.StatusOK, true},
		{"pending faction, member", pending, f.member, http.StatusNotFound, false},
		{"pending faction, admin", pending, f.admin, http.StatusOK, true},
		{"unknown faction", 99999, f.admin, http.StatusNotFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", fmt.Sprintf("/faction/%d", tt.faction), tt.user, nil)
			expectStatus(t, w, tt.want)
			if tt.want != http.StatusOK {
				return
			}
			var res struct {
				Faction             Entities.FactionPage `json:"faction"`
				CanCreateChronology bool                 `json:"can_create_chronology"`
			}
			decodeBody(t, w, &res)
			if res.CanCreateChronology != tt.wantCanCreate {
				t.Errorf("can_create_chronology = %v, want %v", res.CanCreateChronology, tt.wantCanCreate)
			}
			if tt.faction == active && (res.Faction.ParentName == nil || *res.Faction.ParentName != "Realm" || !strings.Contains(res.Faction.DescriptionHtml, "<b>Proud</b>")) {
				t.Errorf("faction = %+v, want parent name and rendered description", res.Faction)
			}
		})
	}
}

func TestGetChronologyEpisodeValues(t *testing.T) {
	tests := []struct {
		name     string
		user     func(f *chronologyFixture) int
		episode  func(f *chronologyFixture) int
		want     int
		wantDate bool
		wantDesc bool
	}{
		{"unauthenticated", func(f *chronologyFixture) int { return 0 }, func(f *chronologyFixture) int {
			return f.addEpisodeIn(t, f.subA, "Scene", f.gregorian, "May 1, 1200", 1, "Summary")
		}, http.StatusUnauthorized, false, false},
		{"member who cannot edit the chronology", func(f *chronologyFixture) int { return f.addUser(t, "other", roleUser) }, func(f *chronologyFixture) int {
			return f.addEpisodeIn(t, f.subA, "Scene", f.gregorian, "May 1, 1200", 1, "Summary")
		}, http.StatusForbidden, false, false},
		{"owner, episode in a subforum without permission", func(f *chronologyFixture) int { return f.member }, func(f *chronologyFixture) int {
			return f.addEpisodeIn(t, f.subB, "Scene", f.gregorian, "May 1, 1200", 1, "Summary")
		}, http.StatusForbidden, false, false},
		{"owner, episode provides both", func(f *chronologyFixture) int { return f.member }, func(f *chronologyFixture) int {
			return f.addEpisodeIn(t, f.subA, "Scene", f.gregorian, "May 1, 1200", 1, "Summary")
		}, http.StatusOK, true, true},
		{"owner, episode in another calendar without summary", func(f *chronologyFixture) int { return f.member }, func(f *chronologyFixture) int {
			return f.addEpisodeIn(t, f.subA, "Scene", f.dragonAge, "9:30 Dragon", 1, "")
		}, http.StatusOK, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			chronologyID := f.addChronology(t, f.member, "ep_date", "ep_summary")
			w := f.do(t, "GET", fmt.Sprintf("/chronology/%d/episode-values/%d", chronologyID, tt.episode(f)), tt.user(f), nil)
			expectStatus(t, w, tt.want)
			if tt.want != http.StatusOK {
				return
			}
			var got Services.EpisodeEventValues
			decodeBody(t, w, &got)
			if got.Date != tt.wantDate || got.Description != tt.wantDesc {
				t.Errorf("values = %+v, want date %v, description %v", got, tt.wantDate, tt.wantDesc)
			}
		})
	}
}

// The chronology event form picks episodes through the autocomplete, which returns topic ids,
// so it also has to return the episode id.
func TestGetEpisodeAutocomplete_ReturnsEpisodeId(t *testing.T) {
	f := newChronologyFixture(t)
	episodeID := f.addEpisodeIn(t, f.subA, "Siege of the Keep", 0, "", 0, "")
	for _, path := range []string{"/episode-autocomplete/Siege", "/episode-autocomplete/Siege?is_mine=true"} {
		w := f.do(t, "GET", path, f.member, nil)
		expectStatus(t, w, http.StatusOK)
		var items []struct {
			Id        int    `json:"id"`
			Name      string `json:"name"`
			EpisodeId *int64 `json:"episode_id"`
		}
		decodeBody(t, w, &items)
		if len(items) != 1 || items[0].EpisodeId == nil || int(*items[0].EpisodeId) != episodeID {
			t.Errorf("%s: items = %+v, want the episode id %d", path, items, episodeID)
		}
	}
}

// Updating an event to link a scene runs the same subforum check as creating one.
func TestUpdateChronologyEvent_LinkEpisodeSubforumAccess(t *testing.T) {
	tests := []struct {
		name     string
		subforum func(f *chronologyFixture) int
		want     int
	}{
		{"scene the owner can read", func(f *chronologyFixture) int { return f.subA }, http.StatusOK},
		{"scene in a subforum the owner cannot read", func(f *chronologyFixture) int { return f.subB }, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			chronologyID := f.addChronology(t, f.member, "ep_date", "ep_summary")
			eventID := f.createEvent(t, chronologyID, f.member, manualEvent("Battle", 1200))
			episodeID := f.addEpisodeIn(t, tt.subforum(f), "Scene", f.gregorian, "May 1, 1200", 1, "Summary")

			w := f.do(t, "POST", fmt.Sprintf("/chronology-event/update/%d", eventID), f.member, map[string]interface{}{"episode_id": episodeID})
			expectStatus(t, w, tt.want)
			linked := f.count(t, "SELECT COUNT(*) FROM chronology_events WHERE id = ? AND episode_id = ?", eventID, episodeID)
			if wantLinked := tt.want == http.StatusOK; (linked == 1) != wantLinked {
				t.Errorf("event linked = %v, want %v", linked == 1, wantLinked)
			}
		})
	}
}

// The chronology form and the event date input load calendars without admin rights.
func TestPublicCalendarEndpoints(t *testing.T) {
	f := newChronologyFixture(t)

	w := f.do(t, "GET", "/calendars", 0, nil)
	expectStatus(t, w, http.StatusOK)
	var options []struct {
		Id   int    `json:"id"`
		Name string `json:"name"`
	}
	decodeBody(t, w, &options)
	if len(options) != 3 {
		t.Errorf("calendars = %+v, want the 3 seeded ones", options)
	}

	w = f.do(t, "GET", fmt.Sprintf("/calendar/%d", f.gregorian), 0, nil)
	expectStatus(t, w, http.StatusOK)
	var calendar Entities.FreeFormatDateSetting
	decodeBody(t, w, &calendar)
	if calendar.Name != "Gregorian Calendar" || len(calendar.FreeFormatDate.Placeholders) != 3 {
		t.Errorf("calendar = %+v, want the Gregorian calendar with its placeholders", calendar)
	}

	expectStatus(t, f.do(t, "GET", "/calendar/99999", 0, nil), http.StatusNotFound)
}
