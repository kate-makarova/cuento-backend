package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func intPtr(v int) *int       { return &v }
func int64Ptr(v int64) *int64 { return &v }

func TestChronologyEventLevel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		placement chronologyEventPlacement
		want      int
		wantErr   error
	}{
		{"top level event", chronologyEventPlacement{}, 0, nil},
		{"top level group", chronologyEventPlacement{eventIsGroup: true}, 0, nil},
		{"event in a top level group", chronologyEventPlacement{parentLevel: intPtr(0), parentIsGroup: true}, 1, nil},
		{"event at the deepest level", chronologyEventPlacement{parentLevel: intPtr(1), parentIsGroup: true}, 2, nil},
		{"group in a top level group", chronologyEventPlacement{parentLevel: intPtr(0), parentIsGroup: true, eventIsGroup: true}, 1, nil},
		{"group at the deepest level", chronologyEventPlacement{parentLevel: intPtr(1), parentIsGroup: true, eventIsGroup: true}, 0, ErrEventTooDeep},
		{"event below the deepest level", chronologyEventPlacement{parentLevel: intPtr(2), parentIsGroup: true}, 0, ErrEventTooDeep},
		{"group whose events would go too deep", chronologyEventPlacement{parentLevel: intPtr(0), parentIsGroup: true, eventIsGroup: true, hasDescendants: true, subtreeHeight: 2}, 0, ErrEventTooDeep},
		{"group with one level of events moved down", chronologyEventPlacement{parentLevel: intPtr(0), parentIsGroup: true, eventIsGroup: true, hasDescendants: true, subtreeHeight: 1}, 1, nil},
		{"parent is not a group", chronologyEventPlacement{parentLevel: intPtr(0)}, 0, ErrEventParentNotGroup},
		{"parent is the event or inside it", chronologyEventPlacement{parentLevel: intPtr(0), parentIsGroup: true, insideSelf: true, eventIsGroup: true}, 0, ErrEventParentCycle},
		{"group with events stops being a group", chronologyEventPlacement{hasDescendants: true, subtreeHeight: 1}, 0, ErrEventGroupHasEvents},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := chronologyEventLevel(tt.placement)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Errorf("level = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestOrderEventGroupsAsTree(t *testing.T) {
	t.Parallel()
	group := func(id int64, parent *int64) Entities.ChronologyEventGroup {
		return Entities.ChronologyEventGroup{Id: id, ParentEventGroup: parent}
	}
	tests := []struct {
		name   string
		groups []Entities.ChronologyEventGroup
		want   []int64
	}{
		{"empty", nil, []int64{}},
		{"children follow their parent, sibling order kept", []Entities.ChronologyEventGroup{
			group(1, nil), group(2, nil), group(3, int64Ptr(2)), group(4, int64Ptr(1)), group(5, int64Ptr(2)),
		}, []int64{1, 4, 2, 3, 5}},
		{"parent missing from the list counts as top level", []Entities.ChronologyEventGroup{
			group(7, int64Ptr(99)), group(8, nil),
		}, []int64{7, 8}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := []int64{}
			for _, g := range orderEventGroupsAsTree(tt.groups) {
				got = append(got, g.Id)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("order = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNestChronologyEvents(t *testing.T) {
	t.Parallel()
	ev := func(id int64, parent *int64) Entities.ChronologyEvent {
		return Entities.ChronologyEvent{Id: id, ParentEventGroup: parent, Children: []Entities.ChronologyEvent{}}
	}
	tests := []struct {
		name   string
		top    []Entities.ChronologyEvent
		nested []Entities.ChronologyEvent
		want   string
	}{
		{"no groups", []Entities.ChronologyEvent{ev(1, nil), ev(2, nil)}, nil, "1 2"},
		{"two levels in given order", []Entities.ChronologyEvent{ev(1, nil), ev(2, nil)},
			[]Entities.ChronologyEvent{ev(5, int64Ptr(1)), ev(3, int64Ptr(1)), ev(4, int64Ptr(5))}, "1(5(4) 3) 2"},
		{"event whose parent is hidden is left out", []Entities.ChronologyEvent{ev(1, nil)},
			[]Entities.ChronologyEvent{ev(9, int64Ptr(8))}, "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := describeTree(nestChronologyEvents(tt.top, tt.nested)); got != tt.want {
				t.Errorf("tree = %q, want %q", got, tt.want)
			}
		})
	}
}

// describeTree writes ids with their children in parentheses, flagging a nil Children slice
// (which would be sent as null).
func describeTree(events []Entities.ChronologyEvent) string {
	parts := make([]string, len(events))
	for i, e := range events {
		parts[i] = strconv.FormatInt(e.Id, 10)
		if e.Children == nil {
			parts[i] += "<nil>"
		} else if len(e.Children) > 0 {
			parts[i] += "(" + describeTree(e.Children) + ")"
		}
	}
	return strings.Join(parts, " ")
}

func TestBuildChronologyEvent_DescriptionOverride(t *testing.T) {
	t.Parallel()
	mapping := episodeFieldMapping{DescriptionField: "ep_summary", DescriptionIsBBCode: true}
	str := func(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
	tests := []struct {
		name          string
		override      bool
		own           string
		wantHTML      string
		wantFromScene bool
	}{
		{"scene description wins by default", false, "Mine", "Scene text", true},
		{"override shows the event's own", true, "Mine", "Mine", false},
		{"override without own text falls back to the scene", true, "", "Scene text", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			row := chronologyEventRow{
				id: 1, episodeID: sql.NullInt64{Int64: 3, Valid: true}, topicID: sql.NullInt64{Int64: 4, Valid: true},
				episodeName: str("Scene"), description: str(tt.own), episodeDescription: str("Scene text"),
				overrideDescription: tt.override,
			}
			got := buildChronologyEvent(row, mapping, 1)
			if !strings.Contains(got.DescriptionHtml, tt.wantHTML) || got.DescriptionFromEpisode != tt.wantFromScene {
				t.Errorf("description = %q (from scene %v), want %q (from scene %v)", got.DescriptionHtml, got.DescriptionFromEpisode, tt.wantHTML, tt.wantFromScene)
			}
			if !got.OverrideDescription == tt.override {
				t.Errorf("override flag = %v, want %v", got.OverrideDescription, tt.override)
			}
		})
	}
}
