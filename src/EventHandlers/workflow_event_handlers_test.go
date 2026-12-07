package EventHandlers

import (
	"encoding/json"
	"testing"
)

func TestMatchStatusChange(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                 string
		oldStatus, newStatus int
		eventConfig          string
		want                 bool
	}{
		{"new status matches", 0, 1, `{"new_status": 1}`, true},
		{"new status differs", 0, 2, `{"new_status": 1}`, false},
		{"old status matches", 2, 3, `{"old_status": 2}`, true},
		{"old status differs", 1, 3, `{"old_status": 2}`, false},
		{"both match", 2, 0, `{"old_status": 2, "new_status": 0}`, true},
		{"old matches, new differs", 2, 3, `{"old_status": 2, "new_status": 0}`, false},
		{"new matches, old differs", 1, 0, `{"old_status": 2, "new_status": 0}`, false},
		{"explicit nulls match anything", 1, 0, `{"old_status": null, "new_status": null}`, true},
		{"empty object matches anything", 3, 1, `{}`, true},
		{"zero is a real status, not 'any'", 1, 2, `{"new_status": 0}`, false},
		{"invalid JSON matches nothing", 0, 1, `{"new_status": `, false},
		{"wrong type matches nothing", 0, 1, `{"new_status": "1"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := matchStatusChange(tt.oldStatus, tt.newStatus)(json.RawMessage(tt.eventConfig))
			if got != tt.want {
				t.Errorf("matchStatusChange(%d, %d)(%s) = %v, want %v", tt.oldStatus, tt.newStatus, tt.eventConfig, got, tt.want)
			}
		})
	}
}

func TestSubforumInList(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		subforumID int
		list       string
		want       bool
	}{
		{"single id", 3, "3", true},
		{"one of several", 7, "3,7,12", true},
		{"spaces around ids", 7, " 3 , 7 ,12", true},
		{"not in list", 4, "3,7,12", false},
		{"prefix is not a match", 1, "12", false},
		{"empty list", 3, "", false},
		{"junk entries are skipped", 12, "x,,12", true},
		{"subforum 0 never matches junk", 0, "x", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := subforumInList(tt.subforumID, tt.list); got != tt.want {
				t.Errorf("subforumInList(%d, %q) = %v, want %v", tt.subforumID, tt.list, got, tt.want)
			}
		})
	}
}
