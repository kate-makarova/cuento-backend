package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

func TestTopLevelFactionLess_Ordering(t *testing.T) {
	t.Parallel()
	named := func(name string, order *int) Entities.Faction {
		return Entities.Faction{Name: name, CharacterListOrder: order}
	}
	tests := []struct {
		name         string
		a, b         Entities.Faction
		useListOrder bool
		want         bool
	}{
		{"setting off ignores order", named("B", intPtr(1)), named("A", nil), false, false},
		{"setting off sorts by name", named("A", intPtr(5)), named("B", intPtr(1)), false, true},
		{"ordered before unordered", named("Z", intPtr(9)), named("A", nil), true, true},
		{"unordered after ordered", named("A", nil), named("Z", intPtr(9)), true, false},
		{"lower order first", named("Z", intPtr(1)), named("A", intPtr(2)), true, true},
		{"same order falls back to name", named("A", intPtr(3)), named("B", intPtr(3)), true, true},
		{"both unordered sort by name", named("B", nil), named("A", nil), true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Services.TopLevelFactionLess(tt.a, tt.b, tt.useListOrder); got != tt.want {
				t.Errorf("TopLevelFactionLess(%q, %q, %v) = %v, want %v", tt.a.Name, tt.b.Name, tt.useListOrder, got, tt.want)
			}
		})
	}
}

// addFaction inserts an active faction; order may be nil.
func (f *fixture) addFaction(t *testing.T, name string, parentID *int, level int, order *int) int {
	t.Helper()
	return f.insert(t, `INSERT INTO factions (name, parent_id, level, show_on_profile, faction_status, character_list_order)
		VALUES (?, ?, ?, false, ?, ?)`, name, parentID, level, Entities.FactionActive, order)
}

func TestGetCharacterList_FactionOrder(t *testing.T) {
	tests := []struct {
		name    string
		setting *string // nil deletes the setting row
		want    []string
	}{
		{"setting off sorts alphabetically", strPtr("n"), []string{"Alpha", "Alpha.A", "Alpha.B", "Bravo", "Charlie", "Delta", "Echo"}},
		{"setting missing sorts alphabetically", nil, []string{"Alpha", "Alpha.A", "Alpha.B", "Bravo", "Charlie", "Delta", "Echo"}},
		{"setting on puts ordered first, then the rest alphabetically", strPtr("y"), []string{"Delta", "Alpha", "Alpha.A", "Alpha.B", "Charlie", "Bravo", "Echo"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.addFaction(t, "Echo", nil, 0, nil)
			f.addFaction(t, "Delta", nil, 0, intPtr(1))
			f.addFaction(t, "Charlie", nil, 0, intPtr(2))
			alpha := f.addFaction(t, "Alpha", nil, 0, intPtr(2))
			f.addFaction(t, "Bravo", nil, 0, nil)
			// Sub-faction orders are ignored: children stay alphabetical.
			f.addFaction(t, "Alpha.B", &alpha, 1, intPtr(1))
			f.addFaction(t, "Alpha.A", &alpha, 1, nil)

			if tt.setting == nil {
				f.exec(t, "DELETE FROM global_settings WHERE setting_name = 'use_character_list_order'")
			} else {
				f.exec(t, "UPDATE global_settings SET setting_value = ? WHERE setting_name = 'use_character_list_order'", *tt.setting)
			}

			w := f.do(t, "GET", "/character-list", 0, nil)
			expectStatus(t, w, http.StatusOK)
			var factions []Entities.Faction
			if err := json.Unmarshal(w.Body.Bytes(), &factions); err != nil {
				t.Fatalf("decoding character list: %v", err)
			}
			var got []string
			for _, faction := range factions {
				if faction.Id != 0 {
					got = append(got, faction.Name)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("faction order = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpdateFaction_CharacterListOrder(t *testing.T) {
	f := newFixture(t)
	id := f.addFaction(t, "Alpha", nil, 0, nil)
	path := fmt.Sprintf("/faction/update/%d", id)

	steps := []struct {
		name string
		body map[string]interface{}
		want *int
	}{
		{"sets the order", map[string]interface{}{"character_list_order": 3}, intPtr(3)},
		{"absent field keeps the order", map[string]interface{}{"name": "Alpha Renamed"}, intPtr(3)},
		{"null clears the order", map[string]interface{}{"character_list_order": nil}, nil},
	}
	for _, step := range steps {
		w := f.do(t, "POST", path, f.admin, step.body)
		expectStatus(t, w, http.StatusOK)
		if got := factionOrder(t, f, id); !reflect.DeepEqual(got, step.want) {
			t.Errorf("%s: order = %v, want %v", step.name, derefInt(got), derefInt(step.want))
		}
	}
}

func TestUpdateFaction_InvalidOrder(t *testing.T) {
	f := newFixture(t)
	id := f.addFaction(t, "Alpha", nil, 0, nil)
	w := f.do(t, "POST", fmt.Sprintf("/faction/update/%d", id), f.admin, map[string]interface{}{"character_list_order": "first"})
	expectStatus(t, w, http.StatusBadRequest)
}

func TestUpdateFaction_Access(t *testing.T) {
	tests := []struct {
		name string
		user func(f *fixture) int
		want int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"member", func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"admin", func(f *fixture) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			id := f.addFaction(t, "Alpha", nil, 0, nil)
			w := f.do(t, "POST", fmt.Sprintf("/faction/update/%d", id), tt.user(f), map[string]interface{}{"character_list_order": 1})
			expectStatus(t, w, tt.want)
		})
	}
}

func TestCreateFaction_SavesCharacterListOrder(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, "POST", "/faction/create", f.admin, map[string]interface{}{
		"name": "Alpha", "level": 0, "show_on_profile": false, "character_list_order": 4,
	})
	expectStatus(t, w, http.StatusOK)
	var created Entities.Faction
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decoding faction: %v", err)
	}
	if got := factionOrder(t, f, created.Id); got == nil || *got != 4 {
		t.Errorf("order = %v, want 4", derefInt(got))
	}
}

func factionOrder(t *testing.T, f *fixture, id int) *int {
	t.Helper()
	var order sql.NullInt64
	if err := f.db.QueryRow("SELECT character_list_order FROM factions WHERE id = ?", id).Scan(&order); err != nil {
		t.Fatalf("reading faction %d: %v", id, err)
	}
	if !order.Valid {
		return nil
	}
	v := int(order.Int64)
	return &v
}

func derefInt(p *int) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

func strPtr(s string) *string {
	return &s
}
