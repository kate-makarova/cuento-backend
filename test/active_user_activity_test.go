package test

import (
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
)

// activityByUser fetches /active-users/activity as viewerID and indexes logged-in entries by user id.
func activityByUser(t *testing.T, f *fixture, viewerID int) map[int]Controllers.ActiveUserInfo {
	t.Helper()
	w := f.do(t, "GET", "/active-users/activity", viewerID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", w.Code, w.Body.String())
	}
	var list []Controllers.ActiveUserInfo
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	byUser := make(map[int]Controllers.ActiveUserInfo)
	for _, e := range list {
		if !e.IsGuest {
			byUser[e.UserID] = e
		}
	}
	return byUser
}

func TestActiveUserActivity_TopicNamesFollowSubforumAccess(t *testing.T) {
	f := newFixture(t)
	topicA := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Topic in A")
	topicB := f.addTopic(t, f.subB, f.admin, Entities.GeneralTopic, "Topic in B")
	topicPrivate := f.addTopic(t, f.subPrivate, f.admin, Entities.GeneralTopic, "Private topic")
	readerA := f.addUser(t, "reader-a", roleUser)
	readerB := f.addUser(t, "reader-b", roleUser)
	readerPrivate := f.addUser(t, "reader-private", roleUser)
	readerMissing := f.addUser(t, "reader-missing", roleUser)

	activity := Services.SiteFor(f.db).Activity
	for userID, topicID := range map[int]int{readerA: topicA, readerB: topicB, readerPrivate: topicPrivate, readerMissing: 999999} {
		activity.AddUser(userID, "reader")
		activity.UpdateUserLocation(nil, userID, "topic", strconv.Itoa(topicID))
		defer activity.RemoveUser(userID)
	}
	postGuestActivity(t, f, browserUA+" topic-names-a", `{"page_type":"topic","page_id":"`+strconv.Itoa(topicA)+`"}`)
	postGuestActivity(t, f, browserUA+" topic-names-b", `{"page_type":"topic","page_id":"`+strconv.Itoa(topicB)+`"}`)

	tests := []struct {
		name      string
		viewer    int
		reader    int
		wantTopic string // "" = topic id and name hidden
	}{
		{"member sees topic in readable subforum", f.member, readerA, "Topic in A"},
		{"member does not see topic in subforum of another role", f.member, readerB, ""},
		{"member does not see topic in private subforum", f.member, readerPrivate, ""},
		{"admin sees topic in admin subforum", f.admin, readerB, "Topic in B"},
		{"no-role user falls back to guest role: sees A", f.noRole, readerA, "Topic in A"},
		{"no-role user falls back to guest role: not B", f.noRole, readerB, ""},
		{"unauthenticated viewer gets guest access: sees A", 0, readerA, "Topic in A"},
		{"unauthenticated viewer gets guest access: not B", 0, readerB, ""},
		{"missing topic is hidden", f.admin, readerMissing, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, ok := activityByUser(t, f, tt.viewer)[tt.reader]
			if !ok {
				t.Fatalf("reader %d missing from activity", tt.reader)
			}
			if tt.wantTopic == "" {
				if e.CurrentPageId != nil || e.CurrentPageName != nil {
					t.Errorf("topic leaked: id=%v name=%v", e.CurrentPageId, e.CurrentPageName)
				}
				return
			}
			if e.CurrentPageName == nil || *e.CurrentPageName != tt.wantTopic {
				t.Errorf("topic name = %v, want %q", e.CurrentPageName, tt.wantTopic)
			}
		})
	}

	t.Run("guest entries use the same lookup", func(t *testing.T) {
		pageIDA, pageIDB := strconv.Itoa(topicA), strconv.Itoa(topicB)
		if g := guestOnPageName(t, f, f.member, pageIDA); g == nil || *g != "Topic in A" {
			t.Errorf("guest on topic A: name %v, want Topic in A", g)
		}
		if g := guestOnPageName(t, f, f.admin, pageIDB); g == nil || *g != "Topic in B" {
			t.Errorf("guest on topic B for admin: name %v, want Topic in B", g)
		}
	})
}

// guestOnPageName returns the topic name shown to viewerID for the guest on pageID, or nil.
func guestOnPageName(t *testing.T, f *fixture, viewerID int, pageID string) *string {
	t.Helper()
	w := f.do(t, "GET", "/active-users/activity", viewerID, nil)
	var list []Controllers.ActiveUserInfo
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	for _, e := range list {
		if e.IsGuest && e.CurrentPageId != nil && *e.CurrentPageId == pageID && e.CurrentPageName != nil {
			return e.CurrentPageName
		}
	}
	return nil
}
