package Controllers

import (
	"cuento-backend/src/Services"
	"reflect"
	"testing"
)

func TestActiveTopicIDs(t *testing.T) {
	t.Parallel()
	user := func(pageType, pageID string) *Services.UserActivity {
		return &Services.UserActivity{CurrentPageType: pageType, CurrentPageId: pageID}
	}
	guest := func(pageType, pageID string) Services.GuestEntry {
		return Services.GuestEntry{CurrentPageType: pageType, CurrentPageId: pageID}
	}
	tests := []struct {
		name     string
		users    []*Services.UserActivity
		guests   []Services.GuestEntry
		expected []string
	}{
		{"nobody active", nil, nil, []string{}},
		{"no topic pages", []*Services.UserActivity{user("profile", "3"), user("direct-chat", "9")}, []Services.GuestEntry{guest("index", "")}, []string{}},
		{"users and guests on topics", []*Services.UserActivity{user("topic", "1"), user("topic", "2")}, []Services.GuestEntry{guest("topic", "3")}, []string{"1", "2", "3"}},
		{"duplicates collapse", []*Services.UserActivity{user("topic", "1"), user("topic", "1")}, []Services.GuestEntry{guest("topic", "1")}, []string{"1"}},
		{"empty topic id skipped", []*Services.UserActivity{user("topic", "")}, []Services.GuestEntry{guest("topic", "")}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := activeTopicIDs(tt.users, tt.guests); !reflect.DeepEqual(got, tt.expected) {
				t.Errorf("activeTopicIDs() = %v, want %v", got, tt.expected)
			}
		})
	}
}
