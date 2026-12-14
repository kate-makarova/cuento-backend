package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"fmt"
	"net/http"
	"testing"
)

func (f *fixture) addMap(t *testing.T, creatorID int) int {
	t.Helper()
	return f.insert(t, "INSERT INTO interactive_maps (title, config, is_public, creator_id) VALUES ('World', '{}', 1, ?)", creatorID)
}

func canEditChronology(t *testing.T, f *chronologyFixture, userID, chronologyID int) bool {
	t.Helper()
	rights, err := Services.LoadEntityRights(f.db, userID, Services.EntityChronology)
	if err != nil {
		t.Fatalf("LoadEntityRights: %v", err)
	}
	return rights.Can(Services.ActionEdit, chronologyID, f.admin)
}

// Grants to users, characters, factions and roles reach the right users.
func TestLoadEntityRights_Subjects(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *chronologyFixture, chronologyID int) (userID int)
		want  bool
	}{
		{"user grant", func(f *chronologyFixture, id int) int {
			f.grantEntity(t, "user", f.member, "chronology", "edit", "one", id)
			return f.member
		}, true},
		{"user grant on another chronology", func(f *chronologyFixture, id int) int {
			f.grantEntity(t, "user", f.member, "chronology", "edit", "one", id+1)
			return f.member
		}, false},
		{"active character's owner", func(f *chronologyFixture, id int) int {
			character, _ := f.addCharacter(t, f.subA, f.member, "Arya")
			f.grantEntity(t, "character", character, "chronology", "edit", "one", id)
			return f.member
		}, true},
		{"inactive character's owner", func(f *chronologyFixture, id int) int {
			character, _ := f.addCharacter(t, f.subA, f.member, "Arya")
			f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.InactiveCharacter, character)
			f.grantEntity(t, "character", character, "chronology", "edit", "one", id)
			return f.member
		}, false},
		{"character's former owner", func(f *chronologyFixture, id int) int {
			character, _ := f.addCharacter(t, f.subA, f.member, "Arya")
			other := f.addUser(t, "new-owner", roleUser)
			f.exec(t, "UPDATE character_base SET user_id = ? WHERE id = ?", other, character)
			f.grantEntity(t, "character", character, "chronology", "edit", "one", id)
			return f.member
		}, false},
		{"character's new owner", func(f *chronologyFixture, id int) int {
			character, _ := f.addCharacter(t, f.subA, f.member, "Arya")
			other := f.addUser(t, "new-owner", roleUser)
			f.exec(t, "UPDATE character_base SET user_id = ? WHERE id = ?", other, character)
			f.grantEntity(t, "character", character, "chronology", "edit", "one", id)
			return other
		}, true},
		{"member of a sub-faction of the granted faction", func(f *chronologyFixture, id int) int {
			realm := f.addFaction(t, "Realm", nil, 0, nil)
			house := f.addFaction(t, "House", &realm, 1, nil)
			character, _ := f.addCharacter(t, f.subA, f.member, "Arya")
			f.exec(t, "INSERT INTO character_faction (character_id, faction_id) VALUES (?, ?)", character, house)
			f.grantEntity(t, "faction", realm, "chronology", "edit", "one", id)
			return f.member
		}, true},
		{"member of the parent of the granted faction", func(f *chronologyFixture, id int) int {
			realm := f.addFaction(t, "Realm", nil, 0, nil)
			house := f.addFaction(t, "House", &realm, 1, nil)
			character, _ := f.addCharacter(t, f.subA, f.member, "Arya")
			f.exec(t, "INSERT INTO character_faction (character_id, faction_id) VALUES (?, ?)", character, realm)
			f.grantEntity(t, "faction", house, "chronology", "edit", "one", id)
			return f.member
		}, false},
		{"inactive member of the granted faction", func(f *chronologyFixture, id int) int {
			realm := f.addFaction(t, "Realm", nil, 0, nil)
			character, _ := f.addCharacter(t, f.subA, f.member, "Arya")
			f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.InactiveCharacter, character)
			f.exec(t, "INSERT INTO character_faction (character_id, faction_id) VALUES (?, ?)", character, realm)
			f.grantEntity(t, "faction", realm, "chronology", "edit", "one", id)
			return f.member
		}, false},
		{"role grant on one chronology", func(f *chronologyFixture, id int) int {
			f.grantEntity(t, "role", roleUser, "chronology", "edit", "one", id)
			return f.member
		}, true},
		{"guest role grant reaches members too", func(f *chronologyFixture, id int) int {
			f.grantEntity(t, "role", roleGuest, "chronology", "edit", "one", id)
			return f.member
		}, true},
		{"user grant does not reach a guest", func(f *chronologyFixture, id int) int {
			f.grantEntity(t, "user", f.member, "chronology", "edit", "one", id)
			return 0
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			chronologyID := f.addChronology(t, f.admin, "", "")
			userID := tt.setup(f, chronologyID)
			if got := canEditChronology(t, f, userID, chronologyID); got != tt.want {
				t.Errorf("can edit = %v, want %v", got, tt.want)
			}
		})
	}
}

func roleGrantCount(t *testing.T, f *fixture, roleID int, entityType, action, scope string) int {
	t.Helper()
	return f.count(t, `SELECT COUNT(*) FROM entity_permissions WHERE subject_type = 'role' AND subject_id = ?
		AND entity_type = ? AND action = ? AND scope = ?`, roleID, entityType, action, scope)
}

func TestInitEntityPermissions_Defaults(t *testing.T) {
	f := newFixture(t)
	checks := []struct {
		role                  int
		entity, action, scope string
		want                  int
	}{
		{roleUser, "chronology", "create", "all", 1},
		{roleUser, "chronology", "edit", "own", 1},
		{roleUser, "chronology", "edit", "all", 0},
		{roleAdmin, "chronology", "edit", "all", 1},
		{roleUser, "playlist", "delete", "own", 1},
		{roleUser, "map", "edit", "own", 1},
		{roleAdmin, "map", "delete", "all", 1},
		{roleUser, "faction", "edit", "all", 0},
		{roleAdmin, "faction", "approve", "all", 1},
	}
	for _, c := range checks {
		if got := roleGrantCount(t, f, c.role, c.entity, c.action, c.scope); got != c.want {
			t.Errorf("role %d %s %s %s: %d grants, want %d", c.role, c.entity, c.action, c.scope, got, c.want)
		}
	}
	if n := f.count(t, "SELECT COUNT(*) FROM global_settings WHERE setting_name LIKE 'entity_permissions_seeded_%'"); n != len(Services.EntityCatalogue) {
		t.Errorf("%d types marked, want %d", n, len(Services.EntityCatalogue))
	}
}

func TestInitEntityPermissions_ConvertsLegacyPermissions(t *testing.T) {
	f := newFixture(t)
	// Pretend the forum predates entity permissions: no chronology grants or marker, and an
	// admin had given edit_others_chronology to members.
	f.exec(t, "DELETE FROM entity_permissions WHERE entity_type = 'chronology'")
	f.exec(t, "DELETE FROM global_settings WHERE setting_name = 'entity_permissions_seeded_chronology'")
	f.grantBackendPermission(t, roleUser, "edit_others_chronology")
	f.grantBackendPermission(t, roleAdmin, "create_chronology")

	if err := Services.InitEntityPermissions(f.db); err != nil {
		t.Fatalf("InitEntityPermissions: %v", err)
	}
	checks := []struct {
		role          int
		action, scope string
		want          int
	}{
		{roleUser, "edit", "all", 1},    // from edit_others_chronology
		{roleUser, "delete", "all", 1},  // edit_others covered delete too
		{roleAdmin, "edit", "all", 0},   // replaced: only roles holding the key keep it
		{roleUser, "edit", "own", 1},    // not covered by a held key: default
		{roleAdmin, "create", "all", 1}, // from create_chronology
		{roleUser, "create", "all", 0},  // replaced by the legacy holders
	}
	for _, c := range checks {
		if got := roleGrantCount(t, f, c.role, "chronology", c.action, c.scope); got != c.want {
			t.Errorf("role %d %s %s: %d grants, want %d", c.role, c.action, c.scope, got, c.want)
		}
	}
	if n := f.count(t, "SELECT COUNT(*) FROM role_permission WHERE type = 3 AND permission IN ('edit_others_chronology', 'create_chronology')"); n != 0 {
		t.Errorf("%d legacy rows left, want 0", n)
	}
}

func TestInitEntityPermissions_RunsOncePerType(t *testing.T) {
	f := newFixture(t)
	before := f.count(t, "SELECT COUNT(*) FROM entity_permissions")
	f.revokeRoleEntity(t, roleUser, "chronology", "all", "create")
	if err := Services.InitEntityPermissions(f.db); err != nil {
		t.Fatalf("InitEntityPermissions: %v", err)
	}
	if got := f.count(t, "SELECT COUNT(*) FROM entity_permissions"); got != before-1 {
		t.Errorf("%d grants after a second run, want %d (a removed grant must stay removed)", got, before-1)
	}
}

// permissionStrings returns every role_permission row as the matrix save expects it.
func permissionStrings(t *testing.T, f *fixture) []string {
	t.Helper()
	rows, err := f.db.Query("SELECT rp.type, r.name, rp.permission FROM role_permission rp JOIN roles r ON r.id = rp.role_id")
	if err != nil {
		t.Fatalf("loading permissions: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var typ int
		var role, perm string
		if err := rows.Scan(&typ, &role, &perm); err != nil {
			t.Fatalf("scanning permissions: %v", err)
		}
		out = append(out, fmt.Sprintf("%d.%s.%s", typ, role, perm))
	}
	return out
}

func TestUpdatePermissionMatrix_EntityGrants(t *testing.T) {
	f := newFixture(t)
	f.grantEntity(t, "user", f.member, "chronology", "edit", "one", 42)
	body := map[string]interface{}{
		"permissions": permissionStrings(t, f),
		"entity_permissions": []map[string]interface{}{
			{"role_id": roleUser, "entity_type": "playlist", "action": "create", "scope": "all"},
			{"role_id": roleUser, "entity_type": "faction", "action": "edit", "scope": "own"},    // factions have no owner
			{"role_id": 99, "entity_type": "playlist", "action": "edit", "scope": "all"},         // no such role
			{"role_id": roleUser, "entity_type": "chronology", "action": "edit", "scope": "one"}, // not a matrix scope
		},
	}
	expectStatus(t, f.do(t, "POST", "/permission-matrix/update", f.admin, body), http.StatusOK)

	if n := f.count(t, "SELECT COUNT(*) FROM entity_permissions WHERE subject_type = 'role'"); n != 1 {
		t.Errorf("%d role grants after save, want 1", n)
	}
	if n := roleGrantCount(t, f, roleUser, "playlist", "create", "all"); n != 1 {
		t.Errorf("saved grant missing")
	}
	if n := f.count(t, "SELECT COUNT(*) FROM entity_permissions WHERE subject_type = 'user' AND entity_id = 42"); n != 1 {
		t.Errorf("one-off grant was removed by the matrix save")
	}
}

func TestUpdatePermissionMatrix_WithoutEntityGrantsKeepsThem(t *testing.T) {
	f := newFixture(t)
	before := f.count(t, "SELECT COUNT(*) FROM entity_permissions")
	expectStatus(t, f.do(t, "POST", "/permission-matrix/update", f.admin, map[string]interface{}{"permissions": permissionStrings(t, f)}), http.StatusOK)
	if after := f.count(t, "SELECT COUNT(*) FROM entity_permissions"); after != before {
		t.Errorf("%d entity grants after a save without them, want %d", after, before)
	}
}

func TestGetPermissionMatrix_Shape(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, "GET", "/permission-matrix/get", f.admin, nil)
	expectStatus(t, w, http.StatusOK)
	var res struct {
		Matrices map[string]Services.PermissionMatrixObject `json:"matrices"`
		Entities     Services.EntityPermissionMatrix            `json:"entities"`
		Dependencies Services.PermissionDependencies            `json:"dependencies"`
	}
	decodeBody(t, w, &res)
	if got := res.Dependencies.Subforum["subforum_create_episode_topic"]; len(got) == 0 || got[0] != "/episode/create" {
		t.Errorf("subforum dependencies of create scene topics = %v", got)
	}
	if len(res.Dependencies.Entity["chronology"]["manage_access"]) != 3 {
		t.Errorf("chronology manage_access dependencies = %v", res.Dependencies.Entity["chronology"]["manage_access"])
	}
	sub := res.Matrices["1"]
	if len(sub.Subforums) != 3 {
		t.Errorf("subforum matrix lists %d subforums, want 3", len(sub.Subforums))
	}
	if sub.Permissions["subforum_read"] == "" || !sub.Matrix[fmt.Sprintf("subforum_read:%d", f.subA)][roleUser] {
		t.Errorf("subforum matrix: labels by bare key, values by subforum key expected; got %+v", sub.PermissionOrder)
	}
	if len(res.Entities.Types) != len(Services.EntityCatalogue) || res.Entities.Types[0].Type != "chronology" {
		t.Errorf("entity types = %+v", res.Entities.Types)
	}
	if len(res.Entities.Grants) == 0 {
		t.Errorf("no role entity grants returned")
	}
	expectStatus(t, f.do(t, "GET", "/permission-matrix/get", f.member, nil), http.StatusForbidden)
}

func TestEntityAccessEndpoints_Access(t *testing.T) {
	endpoints := map[string]func(f *chronologyFixture, chronologyID, grantID int) (string, string, interface{}){
		"list": func(_ *chronologyFixture, id, _ int) (string, string, interface{}) {
			return "GET", fmt.Sprintf("/entity-access/chronology/%d", id), nil
		},
		"grant": func(f *chronologyFixture, id, _ int) (string, string, interface{}) {
			return "POST", fmt.Sprintf("/entity-access/chronology/%d/grant", id), map[string]interface{}{"subject_type": "user", "subject_id": f.guestUser, "action": "edit"}
		},
		"revoke": func(_ *chronologyFixture, _, grantID int) (string, string, interface{}) {
			return "POST", fmt.Sprintf("/entity-access/delete/%d", grantID), nil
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
		{"owner whose role lost manage_access", func(f *chronologyFixture) int {
			f.revokeRoleEntity(t, roleUser, "chronology", "own", "manage_access")
			return f.member
		}, http.StatusForbidden},
		{"owner", func(f *chronologyFixture) int { return f.member }, http.StatusOK},
		{"admin", func(f *chronologyFixture) int { return f.admin }, http.StatusOK},
		{"member given manage_access on this chronology", func(f *chronologyFixture) int {
			other := f.addUser(t, "other", roleUser)
			f.grantEntity(t, "user", other, "chronology", "manage_access", "one", 1)
			return other
		}, http.StatusOK},
	}
	for endpoint, build := range endpoints {
		for _, u := range users {
			t.Run(endpoint+"/"+u.name, func(t *testing.T) {
				f := newChronologyFixture(t)
				chronologyID := f.addChronology(t, f.member, "", "")
				if chronologyID != 1 {
					t.Fatalf("chronology id %d, the cases assume 1", chronologyID)
				}
				grantID := f.insert(t, `INSERT INTO entity_permissions (subject_type, subject_id, entity_type, action, scope, entity_id)
					VALUES ('user', ?, 'chronology', 'delete', 'one', ?)`, f.guestUser, chronologyID)
				method, path, body := build(f, chronologyID, grantID)
				expectStatus(t, f.do(t, method, path, u.user(f), body), u.want)
			})
		}
	}
}

func TestEntityAccess_GrantAndRevoke(t *testing.T) {
	f := newChronologyFixture(t)
	mine := f.addChronology(t, f.member, "", "")
	notMine := f.addChronology(t, f.admin, "", "")
	other := f.addUser(t, "other", roleUser)
	update := func(id int) int {
		w := f.do(t, "POST", fmt.Sprintf("/chronology/update/%d", id), other, map[string]interface{}{"title": "Renamed", "free_format_date_id": f.gregorian})
		return w.Code
	}
	if code := update(mine); code != http.StatusForbidden {
		t.Fatalf("before the grant: %d, want 403", code)
	}

	grant := map[string]interface{}{"subject_type": "user", "subject_id": other, "action": "edit"}
	w := f.do(t, "POST", fmt.Sprintf("/entity-access/chronology/%d/grant", mine), f.member, grant)
	expectStatus(t, w, http.StatusOK)
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/entity-access/chronology/%d/grant", mine), f.member, grant), http.StatusOK)
	var res struct {
		Grants  []Services.EntityGrant    `json:"grants"`
		Actions []struct{ Action string } `json:"actions"`
	}
	decodeBody(t, w, &res)
	if len(res.Grants) != 1 || res.Grants[0].SubjectName != "other" || res.Grants[0].Action != "edit" {
		t.Fatalf("grants = %+v, want one edit grant to other", res.Grants)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM entity_permissions WHERE subject_type = 'user' AND subject_id = ?", other); n != 1 {
		t.Errorf("granting twice stored %d rows, want 1", n)
	}
	for _, a := range res.Actions {
		if a.Action == "create" {
			t.Errorf("create offered as a per-chronology action")
		}
	}

	if code := update(mine); code != http.StatusOK {
		t.Errorf("after the grant: %d, want 200", code)
	}
	if code := update(notMine); code != http.StatusForbidden {
		t.Errorf("another chronology after the grant: %d, want 403", code)
	}

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/entity-access/delete/%d", res.Grants[0].ID), f.member, nil), http.StatusOK)
	if code := update(mine); code != http.StatusForbidden {
		t.Errorf("after revoking: %d, want 403", code)
	}
}

func TestEntityAccess_GrantValidation(t *testing.T) {
	tests := []struct {
		name string
		path func(chronologyID int) string
		body func(f *chronologyFixture) map[string]interface{}
		want int
	}{
		{"create is not per chronology", nil, func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"subject_type": "user", "subject_id": f.guestUser, "action": "create"}
		}, http.StatusBadRequest},
		{"unknown subject type", nil, func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"subject_type": "group", "subject_id": 1, "action": "edit"}
		}, http.StatusBadRequest},
		{"missing character", nil, func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"subject_type": "character", "subject_id": 999, "action": "edit"}
		}, http.StatusBadRequest},
		{"unknown entity type", func(id int) string { return fmt.Sprintf("/entity-access/spaceship/%d/grant", id) }, func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"subject_type": "user", "subject_id": f.guestUser, "action": "edit"}
		}, http.StatusNotFound},
		{"missing chronology", func(int) string { return "/entity-access/chronology/999/grant" }, func(f *chronologyFixture) map[string]interface{} {
			return map[string]interface{}{"subject_type": "user", "subject_id": f.guestUser, "action": "edit"}
		}, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newChronologyFixture(t)
			id := f.addChronology(t, f.member, "", "")
			path := fmt.Sprintf("/entity-access/chronology/%d/grant", id)
			if tt.path != nil {
				path = tt.path(id)
			}
			expectStatus(t, f.do(t, "POST", path, f.member, tt.body(f)), tt.want)
			if n := f.count(t, "SELECT COUNT(*) FROM entity_permissions WHERE scope = 'one'"); n != 0 {
				t.Errorf("%d one-off grants stored, want 0", n)
			}
		})
	}
}

func TestEntityGrants_RemovedWithEntity(t *testing.T) {
	f := newChronologyFixture(t)
	id := f.addChronology(t, f.member, "", "")
	f.grantEntity(t, "user", f.guestUser, "chronology", "edit", "one", id)
	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/chronology/delete/%d", id), f.member, nil), http.StatusOK)
	if n := f.count(t, "SELECT COUNT(*) FROM entity_permissions WHERE entity_type = 'chronology' AND scope = 'one'"); n != 0 {
		t.Errorf("%d grants left on the deleted chronology", n)
	}
}

func TestFactionEndpoints_Access(t *testing.T) {
	type call struct {
		method, path string
		body         map[string]interface{}
	}
	endpoints := map[string]func(faction int) call{
		"tree":    func(int) call { return call{"GET", "/faction-tree", nil} },
		"pending": func(int) call { return call{"GET", "/factions/pending", nil} },
		"create": func(int) call {
			return call{"POST", "/faction/create", map[string]interface{}{"name": "New", "level": 0}}
		},
		"update": func(id int) call {
			return call{"POST", fmt.Sprintf("/faction/update/%d", id), map[string]interface{}{"name": "Renamed"}}
		},
		"approve": func(id int) call {
			return call{"POST", fmt.Sprintf("/faction/update/%d", id), map[string]interface{}{"faction_status": 1}}
		},
		"delete": func(id int) call { return call{"GET", fmt.Sprintf("/faction/delete/%d", id), nil} },
	}
	users := []struct {
		name string
		user func(f *fixture) int
		want int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(f *fixture) int { return f.noRole }, http.StatusForbidden},
		{"member", func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"admin", func(f *fixture) int { return f.admin }, http.StatusOK},
	}
	for endpoint, build := range endpoints {
		for _, u := range users {
			t.Run(endpoint+"/"+u.name, func(t *testing.T) {
				f := newFixture(t)
				c := build(f.addFaction(t, "House", nil, 0, nil))
				expectStatus(t, f.do(t, c.method, c.path, u.user(f), c.body), u.want)
			})
		}
	}
}

func TestFactionUpdate_OneOffGrants(t *testing.T) {
	tests := []struct {
		name   string
		action string
		target func(granted, other int) int
		body   map[string]interface{}
		want   int
	}{
		{"edit granted faction", "edit", func(g, _ int) int { return g }, map[string]interface{}{"name": "Renamed"}, http.StatusOK},
		{"edit another faction", "edit", func(_, o int) int { return o }, map[string]interface{}{"name": "Renamed"}, http.StatusForbidden},
		{"status change with edit only", "edit", func(g, _ int) int { return g }, map[string]interface{}{"faction_status": 1}, http.StatusForbidden},
		{"status change with approve", "approve", func(g, _ int) int { return g }, map[string]interface{}{"faction_status": 1}, http.StatusOK},
		{"rename with approve only", "approve", func(g, _ int) int { return g }, map[string]interface{}{"name": "Renamed"}, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			granted := f.addFaction(t, "House", nil, 0, nil)
			other := f.addFaction(t, "Guild", nil, 0, nil)
			f.grantEntity(t, "user", f.member, "faction", tt.action, "one", granted)
			w := f.do(t, "POST", fmt.Sprintf("/faction/update/%d", tt.target(granted, other)), f.member, tt.body)
			expectStatus(t, w, tt.want)
		})
	}
}

func TestFactionPage_AccessFlags(t *testing.T) {
	f := newFixture(t)
	house := f.addFaction(t, "House", nil, 0, nil)
	f.grantEntity(t, "user", f.member, "faction", "edit", "one", house)
	var res struct {
		Access Entities.EntityAccessFlags `json:"access"`
	}
	w := f.do(t, "GET", fmt.Sprintf("/faction/%d", house), f.member, nil)
	expectStatus(t, w, http.StatusOK)
	decodeBody(t, w, &res)
	if !res.Access.CanEdit || res.Access.CanDelete || res.Access.CanManageAccess {
		t.Errorf("member flags = %+v, want edit only", res.Access)
	}
	w = f.do(t, "GET", fmt.Sprintf("/faction/%d", house), f.admin, nil)
	decodeBody(t, w, &res)
	if !res.Access.CanEdit || !res.Access.CanDelete || !res.Access.CanManageAccess {
		t.Errorf("admin flags = %+v, want all", res.Access)
	}
}

func TestDeleteFaction_RemovesItsGrants(t *testing.T) {
	f := newFixture(t)
	house := f.addFaction(t, "House", nil, 0, nil)
	f.grantEntity(t, "user", f.member, "faction", "edit", "one", house)
	f.grantEntity(t, "faction", house, "chronology", "edit", "one", 1)
	expectStatus(t, f.do(t, "GET", fmt.Sprintf("/faction/delete/%d", house), f.admin, nil), http.StatusOK)
	if n := f.count(t, "SELECT COUNT(*) FROM entity_permissions WHERE scope = 'one'"); n != 0 {
		t.Errorf("%d grants left on or to the deleted faction", n)
	}
}

func TestInteractiveMapWrites_Access(t *testing.T) {
	type call struct {
		path string
		body map[string]interface{}
	}
	endpoints := map[string]func(id int) call{
		"update": func(id int) call {
			return call{fmt.Sprintf("/interactive-map/update/%d", id), map[string]interface{}{"title": "Renamed"}}
		},
		"delete": func(id int) call { return call{fmt.Sprintf("/interactive-map/delete/%d", id), nil} },
	}
	users := []struct {
		name string
		user func(f *fixture, mapID int) int
		want int
	}{
		{"unauthenticated", func(f *fixture, _ int) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(f *fixture, _ int) int { return f.noRole }, http.StatusForbidden},
		{"another member", func(f *fixture, _ int) int { return f.addUser(t, "other", roleUser) }, http.StatusForbidden},
		{"creator", func(f *fixture, _ int) int { return f.member }, http.StatusOK},
		{"admin", func(f *fixture, _ int) int { return f.admin }, http.StatusOK},
		{"member given access to this map", func(f *fixture, id int) int {
			other := f.addUser(t, "other", roleUser)
			f.grantEntity(t, "user", other, "map", "edit", "one", id)
			f.grantEntity(t, "user", other, "map", "delete", "one", id)
			return other
		}, http.StatusOK},
	}
	for endpoint, build := range endpoints {
		for _, u := range users {
			t.Run(endpoint+"/"+u.name, func(t *testing.T) {
				f := newFixture(t)
				id := f.addMap(t, f.member)
				c := build(id)
				expectStatus(t, f.do(t, "POST", c.path, u.user(f, id), c.body), u.want)
			})
		}
	}
	t.Run("missing map", func(t *testing.T) {
		f := newFixture(t)
		expectStatus(t, f.do(t, "POST", "/interactive-map/delete/999", f.admin, nil), http.StatusNotFound)
	})
}
