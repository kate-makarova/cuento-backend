package test

import (
	"cuento-backend/src/Services"
	"errors"
	"reflect"
	"sort"
	"testing"
)

// rg builds an EntityRightGrant.
func rg(action, scope string, entityID int) Services.EntityRightGrant {
	return Services.EntityRightGrant{Action: action, Scope: scope, EntityID: entityID}
}

func TestEntityRights_Can(t *testing.T) {
	t.Parallel()
	type grant = Services.EntityRightGrant
	tests := []struct {
		name     string
		userID   int
		grants   []grant
		action   string
		entityID int
		ownerID  int
		want     bool
	}{
		{"no grants", 5, nil, "edit", 1, 5, false},
		{"all reaches any entity", 5, []grant{rg("edit", "all", 0)}, "edit", 1, 9, true},
		{"own reaches own entity", 5, []grant{rg("edit", "own", 0)}, "edit", 1, 5, true},
		{"own does not reach another's entity", 5, []grant{rg("edit", "own", 0)}, "edit", 1, 9, false},
		{"own does not reach an ownerless entity for a guest", 0, []grant{rg("edit", "own", 0)}, "edit", 1, 0, false},
		{"one reaches that entity", 5, []grant{rg("edit", "one", 7)}, "edit", 7, 9, true},
		{"one does not reach another entity", 5, []grant{rg("edit", "one", 7)}, "edit", 8, 9, false},
		{"one does not reach the type as a whole", 5, []grant{rg("create", "one", 7)}, "create", 0, 0, false},
		{"grants add up: role own + one-off", 5, []grant{rg("edit", "own", 0), rg("edit", "one", 7)}, "edit", 7, 9, true},
		{"another action does not count", 5, []grant{rg("delete", "all", 0)}, "edit", 1, 5, false},
		{"type-level action with all", 5, []grant{rg("create", "all", 0)}, "create", 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := Services.BuildEntityRights(tt.userID, tt.grants)
			if got := r.Can(tt.action, tt.entityID, tt.ownerID); got != tt.want {
				t.Errorf("Can(%q, %d, %d) = %v, want %v", tt.action, tt.entityID, tt.ownerID, got, tt.want)
			}
		})
	}
}

func TestEntityRights_CanAllAndCanSome(t *testing.T) {
	t.Parallel()
	type grant = Services.EntityRightGrant
	tests := []struct {
		name             string
		userID           int
		grants           []grant
		wantAll, wantAny bool
	}{
		{"nothing", 5, nil, false, false},
		{"all", 5, []grant{rg("edit", "all", 0)}, true, true},
		{"own", 5, []grant{rg("edit", "own", 0)}, false, true},
		{"own for a guest", 0, []grant{rg("edit", "own", 0)}, false, false},
		{"one", 5, []grant{rg("edit", "one", 3)}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := Services.BuildEntityRights(tt.userID, tt.grants)
			if got := r.CanAll("edit"); got != tt.wantAll {
				t.Errorf("CanAll = %v, want %v", got, tt.wantAll)
			}
			if got := r.CanSome("edit"); got != tt.wantAny {
				t.Errorf("CanSome = %v, want %v", got, tt.wantAny)
			}
		})
	}
}

func TestEntityRights_Flags(t *testing.T) {
	t.Parallel()
	r := Services.BuildEntityRights(5, []Services.EntityRightGrant{rg("edit", "own", 0), rg("manage_access", "one", 2)})
	got := r.Flags(2, 5)
	if !got.CanEdit || got.CanDelete || !got.CanManageAccess {
		t.Errorf("Flags(2, 5) = %+v, want edit and manage access only", got)
	}
}

func TestFactionsWithAncestors(t *testing.T) {
	t.Parallel()
	// 1 > 2 > 3, 4 alone, 5 <-> 6 a cycle
	parent := map[int]int{2: 1, 3: 2, 5: 6, 6: 5}
	tests := []struct {
		name string
		in   []int
		want []int
	}{
		{"none", nil, nil},
		{"top level", []int{1}, []int{1}},
		{"deep", []int{3}, []int{1, 2, 3}},
		{"shared ancestors once", []int{3, 2, 4}, []int{1, 2, 3, 4}},
		{"cycle stops", []int{5}, []int{5, 6}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Services.FactionsWithAncestors(tt.in, parent)
			sort.Ints(got)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("FactionsWithAncestors(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestValidateEntityGrant(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		entityType string
		in         Services.EntityGrantInput
		want       error
	}{
		{"valid user grant", "chronology", Services.EntityGrantInput{SubjectType: "user", SubjectID: 3, Action: "edit"}, nil},
		{"valid faction grant", "faction", Services.EntityGrantInput{SubjectType: "faction", SubjectID: 3, Action: "approve"}, nil},
		{"unknown type", "spaceship", Services.EntityGrantInput{SubjectType: "user", SubjectID: 3, Action: "edit"}, Services.ErrEntityTypeUnknown},
		{"unknown subject type", "chronology", Services.EntityGrantInput{SubjectType: "group", SubjectID: 3, Action: "edit"}, Services.ErrEntitySubjectType},
		{"missing subject", "chronology", Services.EntityGrantInput{SubjectType: "user", SubjectID: 0, Action: "edit"}, Services.ErrEntitySubjectAbsent},
		{"create is not per entity", "chronology", Services.EntityGrantInput{SubjectType: "user", SubjectID: 3, Action: "create"}, Services.ErrEntityGrantInvalid},
		{"action of another type", "map", Services.EntityGrantInput{SubjectType: "user", SubjectID: 3, Action: "approve"}, Services.ErrEntityGrantInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Services.ValidateEntityGrant(tt.entityType, tt.in); !errors.Is(got, tt.want) {
				t.Errorf("ValidateEntityGrant = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidRoleEntityGrant(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		g    Services.RoleEntityGrant
		want bool
	}{
		{"all", Services.RoleEntityGrant{RoleID: 2, EntityType: "playlist", Action: "edit", Scope: "all"}, true},
		{"own on an owned type", Services.RoleEntityGrant{RoleID: 2, EntityType: "playlist", Action: "edit", Scope: "own"}, true},
		{"own on factions (no owner)", Services.RoleEntityGrant{RoleID: 2, EntityType: "faction", Action: "edit", Scope: "own"}, false},
		{"own create", Services.RoleEntityGrant{RoleID: 2, EntityType: "playlist", Action: "create", Scope: "own"}, false},
		{"one belongs to the access panel", Services.RoleEntityGrant{RoleID: 2, EntityType: "playlist", Action: "edit", Scope: "one"}, false},
		{"unknown action", Services.RoleEntityGrant{RoleID: 2, EntityType: "map", Action: "create", Scope: "all"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Services.ValidRoleEntityGrant(tt.g); got != tt.want {
				t.Errorf("ValidRoleEntityGrant(%+v) = %v, want %v", tt.g, got, tt.want)
			}
		})
	}
}

func TestMergeLegacyEntityGrants(t *testing.T) {
	t.Parallel()
	g := func(role int, action, scope string) Services.RoleEntityGrant {
		return Services.RoleEntityGrant{RoleID: role, EntityType: "chronology", Action: action, Scope: scope}
	}
	defaults := []Services.RoleEntityGrant{g(2, "create", "all"), g(2, "edit", "own"), g(3, "edit", "all")}
	tests := []struct {
		name    string
		holders map[string][]int
		want    []Services.RoleEntityGrant
	}{
		{"no legacy keys keeps the defaults", nil, defaults},
		{"a held key replaces what it covers", map[string][]int{"edit_others_chronology": {4}},
			[]Services.RoleEntityGrant{g(2, "create", "all"), g(2, "edit", "own"),
				g(4, "edit", "all"), g(4, "delete", "all"), g(4, "manage_access", "all")}},
		{"create held by guests only", map[string][]int{"create_chronology": {1}},
			[]Services.RoleEntityGrant{g(2, "edit", "own"), g(3, "edit", "all"), g(1, "create", "all")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Services.MergeLegacyEntityGrants(defaults, "chronology", tt.holders)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MergeLegacyEntityGrants = %+v, want %+v", got, tt.want)
			}
		})
	}
}
