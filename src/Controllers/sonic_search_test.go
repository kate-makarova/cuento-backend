package Controllers

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
)

// fakeSonic serves IDs "1".."total" in pages, like Sonic's LIMIT/OFFSET, and counts calls.
type fakeSonic struct {
	total   int
	failAt  int // offset at which fetch fails; -1 = never
	fetches int
}

func (s *fakeSonic) fetch(limit, offset int) ([]string, error) {
	s.fetches++
	if s.failAt >= 0 && offset >= s.failAt {
		return nil, errors.New("sonic down")
	}
	var ids []string
	for i := offset + 1; i <= s.total && len(ids) < limit; i++ {
		ids = append(ids, strconv.Itoa(i))
	}
	return ids, nil
}

// evenOnly hides every odd ID, standing in for the permission filter.
func evenOnly(ids []string) ([]string, error) {
	var out []string
	for _, id := range ids {
		if n, _ := strconv.Atoi(id); n%2 == 0 {
			out = append(out, id)
		}
	}
	return out, nil
}

func keepAll(ids []string) ([]string, error) { return ids, nil }

func evenRange(from, to int) []string {
	var out []string
	for i := from; i <= to; i += 2 {
		out = append(out, strconv.Itoa(i))
	}
	return out
}

func TestCountVisibleResults_Exact(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		total       int
		filter      visibleFilter
		wantCount   int
		wantFetches int
	}{
		{"no hits", 0, keepAll, 0, 1},
		{"fewer than one chunk", 5, keepAll, 5, 1},
		{"above the old cap of 100", 250, keepAll, 250, 1},
		{"several chunks", 2500, keepAll, 2500, 3},
		{"exact chunk boundary asks once more", 2000, keepAll, 2000, 3},
		{"half filtered out", 2500, evenOnly, 1250, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := &fakeSonic{total: tc.total, failAt: -1}
			got, err := countVisibleResults(s.fetch, tc.filter)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantCount {
				t.Errorf("count = %d, want %d", got, tc.wantCount)
			}
			if s.fetches != tc.wantFetches {
				t.Errorf("fetches = %d, want %d", s.fetches, tc.wantFetches)
			}
		})
	}
}

func TestVisibleResultsPage_SkipsVisibleHits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		total       int
		filter      visibleFilter
		skip, want  int
		wantIDs     []string
		wantFetches int
	}{
		{"first page of few hits", 5, keepAll, 0, 20, []string{"1", "2", "3", "4", "5"}, 1},
		{"second page counts only visible hits", 2500, evenOnly, 20, 20, evenRange(42, 80), 1},
		{"page across a chunk boundary", 2500, evenOnly, 490, 20, evenRange(982, 1020), 2},
		{"page in a later chunk", 2500, evenOnly, 1200, 20, evenRange(2402, 2440), 3},
		{"last partial page", 2500, evenOnly, 1240, 20, evenRange(2482, 2500), 3},
		{"skip past the end", 2500, evenOnly, 5000, 20, []string{}, 3},
		{"no hits", 0, keepAll, 0, 20, []string{}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := &fakeSonic{total: tc.total, failAt: -1}
			got, err := visibleResultsPage(s.fetch, tc.filter, tc.skip, tc.want)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.wantIDs) {
				t.Errorf("ids = %v, want %v", got, tc.wantIDs)
			}
			if s.fetches != tc.wantFetches {
				t.Errorf("fetches = %d, want %d", s.fetches, tc.wantFetches)
			}
		})
	}
}

func TestWalkVisibleResults_Errors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		failAt int
		filter visibleFilter
	}{
		{"sonic fails on the first chunk", 0, keepAll},
		{"sonic fails on a later chunk", 1000, keepAll},
		{"filter fails", -1, func([]string) ([]string, error) { return nil, errors.New("db down") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := &fakeSonic{total: 2500, failAt: tc.failAt}
			if _, err := countVisibleResults(s.fetch, tc.filter); err == nil {
				t.Error("count: expected an error")
			}
			if _, err := visibleResultsPage(s.fetch, tc.filter, 1500, 20); err == nil {
				t.Error("page: expected an error")
			}
		})
	}
}

func TestFilterVisibleMetas_KeepsSonicOrder(t *testing.T) {
	t.Parallel()
	metas := []searchResultMeta{
		{id: "1", subforumID: 10, authorID: 100},
		{id: "2", subforumID: 20, authorID: 100},
		{id: "3", subforumID: 10, authorID: 200},
		{id: "4", subforumID: 30, authorID: 100},
	}
	visible := map[int]bool{10: true, 20: true}
	ids := []string{"3", "4", "9", "2", "1"} // Sonic's ranking; 9 no longer exists in the DB

	tests := []struct {
		name             string
		subforum, author int
		want             []string
	}{
		{"no filters", 0, 0, []string{"3", "2", "1"}},
		{"subforum filter", 10, 0, []string{"3", "1"}},
		{"author filter", 0, 100, []string{"2", "1"}},
		{"both filters", 10, 200, []string{"3"}},
		{"filter on a hidden subforum", 30, 0, []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := filterVisibleMetas(ids, metas, tc.subforum, tc.author, visible)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
