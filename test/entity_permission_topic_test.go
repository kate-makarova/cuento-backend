package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// topicEntityKind is a character, its profile, a wanted character or a scene, created with its
// topic in a subforum.
type topicEntityKind struct {
	entityType string
	add        func(t *testing.T, f *fixture, subforumID, ownerID int) int
	// pathID maps the entity id to the id its endpoints take; nil when they are the same.
	pathID func(t *testing.T, f *fixture, entityID int) int
}

var (
	characterKind = topicEntityKind{Services.EntityCharacter, func(t *testing.T, f *fixture, subforumID, ownerID int) int {
		id, _ := f.addCharacter(t, subforumID, ownerID, "Erzulie")
		return id
	}, nil}
	wantedKind = topicEntityKind{Services.EntityWantedCharacter, func(t *testing.T, f *fixture, subforumID, ownerID int) int {
		id, _ := f.addWantedCharacter(t, subforumID, ownerID, "Wanted", Entities.ActiveWantedCharacter)
		return id
	}, nil}
	episodeKind = topicEntityKind{Services.EntityEpisode, func(t *testing.T, f *fixture, subforumID, ownerID int) int {
		topicID := f.addTopic(t, subforumID, ownerID, Entities.EpisodeTopic, "Scene")
		return f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, 'Scene')", topicID)
	}, nil}
	// Profile endpoints take the character id; grants are on the profile id.
	profileKind = topicEntityKind{Services.EntityCharacterProfile, func(t *testing.T, f *fixture, subforumID, ownerID int) int {
		characterID, _ := f.addCharacter(t, subforumID, ownerID, "Erzulie")
		return f.queryInt(t, "SELECT id FROM character_profile_base WHERE character_id = ?", characterID)
	}, func(t *testing.T, f *fixture, profileID int) int {
		return f.queryInt(t, "SELECT character_id FROM character_profile_base WHERE id = ?", profileID)
	}}
)

// queryInt returns the single int a query selects.
func (f *fixture) queryInt(t *testing.T, query string, args ...interface{}) int {
	t.Helper()
	var v int
	if err := f.db.QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

// topicEntityCase is one caller of an entity endpoint. The entity is owned by f.member and lives
// in subforum(f); setup may add grants and returns the caller.
type topicEntityCase struct {
	name     string
	subforum func(f *fixture) int
	caller   func(t *testing.T, f *fixture, kind topicEntityKind, entityID int) int
	want     int
}

func memberCaller(t *testing.T, f *fixture, _ topicEntityKind, _ int) int { return f.member }
func adminCaller(t *testing.T, f *fixture, _ topicEntityKind, _ int) int  { return f.admin }

func otherMemberCaller(t *testing.T, f *fixture, _ topicEntityKind, _ int) int {
	return f.addUser(t, "other", roleUser)
}

// participantCaller returns a member with no grant whose character takes part in the scene.
func participantCaller(t *testing.T, f *fixture, _ topicEntityKind, episodeID int) int {
	id := f.addUser(t, "participant", roleUser)
	characterID, _ := f.addCharacter(t, f.subA, id, "Participant")
	f.exec(t, "INSERT INTO episode_character (episode_id, character_id) VALUES (?, ?)", episodeID, characterID)
	return id
}

// grantedCaller returns a caller holding a one-off grant of action on the entity.
func grantedCaller(action string, roles ...int) func(t *testing.T, f *fixture, kind topicEntityKind, entityID int) int {
	return func(t *testing.T, f *fixture, kind topicEntityKind, entityID int) int {
		id := f.addUser(t, "grantee", roles...)
		f.grantEntity(t, Services.SubjectUser, id, kind.entityType, action, Services.ScopeOne, entityID)
		return id
	}
}

// topicEntityAccessCases cover both permission layers: the global role (endpoint permission),
// read access to the entity's subforum and the entity right itself.
func topicEntityAccessCases(action string, ownerAllowed int) []topicEntityCase {
	subA := func(f *fixture) int { return f.subA }
	subB := func(f *fixture) int { return f.subB }
	return []topicEntityCase{
		{"unauthenticated", subA, func(*testing.T, *fixture, topicEntityKind, int) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", subA, func(_ *testing.T, f *fixture, _ topicEntityKind, _ int) int { return f.noRole }, http.StatusForbidden},
		{"owner", subA, memberCaller, ownerAllowed},
		{"another member without a grant", subA, otherMemberCaller, http.StatusForbidden},
		{"member granted this entity, read access", subA, grantedCaller(action, roleUser), http.StatusOK},
		// The grant does not lift the subforum ACL: members can read subA only.
		{"member granted this entity, read access to another subforum only", subB, grantedCaller(action, roleUser), http.StatusForbidden},
		// The guest role reads subA but holds no endpoint permission.
		{"guest-role user granted this entity", subA, grantedCaller(action, roleGuest), http.StatusForbidden},
		{"admin (all entities), read access", subB, adminCaller, http.StatusOK},
		// Admins hold the action on every entity but are not listed on the private subforum.
		{"admin (all entities), no read access", func(f *fixture) int { return f.subPrivate }, adminCaller, http.StatusForbidden},
	}
}

func runTopicEntityCases(t *testing.T, kind topicEntityKind, pathFormat string, body interface{}, cases []topicEntityCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(kind.entityType+"/"+tt.name, func(t *testing.T) {
			f := newFixture(t)
			entityID := kind.add(t, f, tt.subforum(f), f.member)
			caller := tt.caller(t, f, kind, entityID)
			pathID := entityID
			if kind.pathID != nil {
				pathID = kind.pathID(t, f, entityID)
			}
			w := f.do(t, "POST", fmt.Sprintf(pathFormat, pathID), caller, body)
			expectStatus(t, w, tt.want)
		})
	}
}

func TestTopicEntityStatusChange_Access(t *testing.T) {
	cases := topicEntityAccessCases(Services.ActionChangeStatus, http.StatusOK)
	runTopicEntityCases(t, characterKind, "/character/deactivate/%d", nil, cases)
	runTopicEntityCases(t, wantedKind, "/wanted-character/deactivate/%d", nil, cases)
	runTopicEntityCases(t, episodeKind, "/episode/deactivate/%d", nil, cases)
}

// The status picker in the scene header: participants may change it, and so may anyone holding
// change_status on the scene (e.g. admins), without being a participant.
func TestUpdateEpisodeStatus_Access(t *testing.T) {
	body := map[string]int{"status": int(Entities.InactiveEpisode)}
	cases := append(topicEntityAccessCases(Services.ActionChangeStatus, http.StatusOK),
		topicEntityCase{"participant without a grant", func(f *fixture) int { return f.subA }, participantCaller, http.StatusOK})
	runTopicEntityCases(t, episodeKind, "/episode/%d/status", body, cases)
}

func TestUpdateEpisodeStatus_AdminActivatesInactiveScene(t *testing.T) {
	f := newFixture(t)
	episodeID := episodeKind.add(t, f, f.subA, f.member)
	f.exec(t, "UPDATE episode_base SET episode_status = ? WHERE id = ?", Entities.InactiveEpisode, episodeID)

	w := f.do(t, "POST", fmt.Sprintf("/episode/%d/status", episodeID), f.admin, map[string]int{"status": int(Entities.ActiveEpisode)})
	expectStatus(t, w, http.StatusOK)
	if got := f.queryInt(t, "SELECT episode_status FROM episode_base WHERE id = ?", episodeID); got != int(Entities.ActiveEpisode) {
		t.Errorf("episode_status = %d, want %d", got, Entities.ActiveEpisode)
	}
}

func TestCharacterAccept_Access(t *testing.T) {
	// Owners may not accept their own characters by default.
	cases := topicEntityAccessCases(Services.ActionAccept, http.StatusForbidden)
	runTopicEntityCases(t, characterKind, "/character/decline/%d", nil, cases)
}

func TestTopicEntityEdit_Access(t *testing.T) {
	body := map[string]interface{}{"name": "Renamed"}
	runTopicEntityCases(t, characterKind, "/character/update/%d", body, topicEntityAccessCases(Services.ActionEditSheet, http.StatusOK))
	runTopicEntityCases(t, wantedKind, "/wanted-character/update/%d", body, topicEntityAccessCases(Services.ActionEdit, http.StatusOK))
	runTopicEntityCases(t, episodeKind, "/episode/update/%d", body, topicEntityAccessCases(Services.ActionEditHeader, http.StatusOK))
	runTopicEntityCases(t, profileKind, "/character-profile/update/%d", map[string]interface{}{"signature": "changed"},
		topicEntityAccessCases(Services.ActionEdit, http.StatusOK))
}

func TestCharacterSheetAndProfile_SeparateGrants(t *testing.T) {
	f := newFixture(t)
	characterID, _ := f.addCharacter(t, f.subA, f.member, "Erzulie")
	profileID := f.queryInt(t, "SELECT id FROM character_profile_base WHERE character_id = ?", characterID)
	sheetEditor := grantedCaller(Services.ActionEditSheet, roleUser)(t, f, characterKind, characterID)
	profileEditor := f.addUser(t, "profile-editor", roleUser)
	f.grantEntity(t, Services.SubjectUser, profileEditor, Services.EntityCharacterProfile, Services.ActionEdit, Services.ScopeOne, profileID)

	sheet := fmt.Sprintf("/character/update/%d", characterID)
	profile := fmt.Sprintf("/character-profile/update/%d", characterID)
	expectStatus(t, f.do(t, "POST", sheet, sheetEditor, map[string]interface{}{"name": "Renamed"}), http.StatusOK)
	expectStatus(t, f.do(t, "POST", profile, sheetEditor, map[string]interface{}{"signature": "changed"}), http.StatusForbidden)
	expectStatus(t, f.do(t, "POST", profile, profileEditor, map[string]interface{}{"signature": "changed"}), http.StatusOK)
	expectStatus(t, f.do(t, "POST", sheet, profileEditor, map[string]interface{}{"name": "Again"}), http.StatusForbidden)
}

func TestTopicEntity_NotFound(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{"/character/deactivate/999999", "/wanted-character/deactivate/999999", "/episode/update/999999"} {
		w := f.do(t, "POST", path, f.admin, map[string]interface{}{"name": "x"})
		expectStatus(t, w, http.StatusNotFound)
	}
}

func TestGetTopic_EntityAccess(t *testing.T) {
	type topicFlags struct {
		canEdit, canManageAccess, hasAccess, canChangeStatus bool
	}
	tests := []struct {
		name   string
		kind   topicEntityKind
		caller func(t *testing.T, f *fixture, kind topicEntityKind, entityID int) int
		want   topicFlags
	}{
		{"character owner", characterKind, memberCaller, topicFlags{true, true, true, false}},
		{"character, another member", characterKind, otherMemberCaller, topicFlags{false, false, true, false}},
		{"character, anonymous", characterKind, func(*testing.T, *fixture, topicEntityKind, int) int { return 0 }, topicFlags{false, false, true, false}},
		{"character, admin", characterKind, adminCaller, topicFlags{true, true, true, false}},
		{"character, member granted edit_sheet", characterKind, grantedCaller(Services.ActionEditSheet, roleUser), topicFlags{true, false, true, false}},
		{"character, member granted manage_access", characterKind, grantedCaller(Services.ActionManageAccess, roleUser), topicFlags{false, true, true, false}},
		// change_status on a character is no scene status: the flag stays off outside scenes.
		{"character, member granted change_status", characterKind, grantedCaller(Services.ActionChangeStatus, roleUser), topicFlags{false, false, true, false}},
		{"wanted character owner", wantedKind, memberCaller, topicFlags{true, true, true, false}},
		{"wanted character, member granted edit", wantedKind, grantedCaller(Services.ActionEdit, roleUser), topicFlags{true, false, true, false}},
		{"scene owner", episodeKind, memberCaller, topicFlags{true, true, true, true}},
		{"scene, another member", episodeKind, otherMemberCaller, topicFlags{false, false, true, false}},
		{"scene, anonymous", episodeKind, func(*testing.T, *fixture, topicEntityKind, int) int { return 0 }, topicFlags{false, false, true, false}},
		{"scene, participant without a grant", episodeKind, participantCaller, topicFlags{false, false, true, true}},
		{"scene, member granted change_status", episodeKind, grantedCaller(Services.ActionChangeStatus, roleUser), topicFlags{false, false, true, true}},
		{"scene, member granted edit_header", episodeKind, grantedCaller(Services.ActionEditHeader, roleUser), topicFlags{true, false, true, false}},
		{"scene, admin", episodeKind, adminCaller, topicFlags{true, true, true, true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			entityID := tt.kind.add(t, f, f.subA, f.member)
			caller := tt.caller(t, f, tt.kind, entityID)
			var topicID int
			table := map[string]string{
				Services.EntityCharacter:       "character_base",
				Services.EntityWantedCharacter: "wanted_character_base",
				Services.EntityEpisode:         "episode_base",
			}[tt.kind.entityType]
			if err := f.db.QueryRow("SELECT topic_id FROM "+table+" WHERE id = ?", entityID).Scan(&topicID); err != nil {
				t.Fatalf("loading topic id: %v", err)
			}

			got := getTopicAccess(t, f, topicID, caller)
			flags := topicFlags{got.CanEdit != nil && *got.CanEdit, got.EntityAccess != nil && got.EntityAccess.CanManageAccess, got.EntityAccess != nil,
				got.EntityAccess != nil && got.EntityAccess.CanChangeStatus}
			if flags != tt.want {
				t.Errorf("flags = %+v, want %+v", flags, tt.want)
			}
			if got.EntityAccess != nil && (got.EntityAccess.EntityType != tt.kind.entityType || got.EntityAccess.EntityID != entityID) {
				t.Errorf("entity_access = %+v, want %s %d", *got.EntityAccess, tt.kind.entityType, entityID)
			}
		})
	}
}

func TestGetTopic_GeneralTopicHasNoEntityAccess(t *testing.T) {
	f := newFixture(t)
	topicID := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Talk")
	got := getTopicAccess(t, f, topicID, f.member)
	if got.EntityAccess != nil {
		t.Errorf("entity_access = %+v, want none", *got.EntityAccess)
	}
	if got.CanEdit == nil || !*got.CanEdit {
		t.Errorf("can_edit = %v, want the subforum edit-own permission to apply", got.CanEdit)
	}
}

type topicAccessResponse struct {
	CanEdit      *bool                       `json:"can_edit"`
	EntityAccess *Entities.TopicEntityAccess `json:"entity_access"`
}

func getTopicAccess(t *testing.T, f *fixture, topicID, viewer int) topicAccessResponse {
	t.Helper()
	w := f.do(t, "GET", fmt.Sprintf("/topic/get/%d", topicID), viewer, nil)
	expectStatus(t, w, http.StatusOK)
	var got topicAccessResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding topic: %v", err)
	}
	return got
}

func TestInitEntityPermissions_ConvertsSubforumPermissions(t *testing.T) {
	f := newFixture(t)
	// Pretend the forum predates entity permissions for topic-backed entities.
	f.exec(t, "DELETE FROM entity_permissions WHERE entity_type IN ('character', 'wanted_character', 'episode')")
	f.exec(t, "DELETE FROM global_settings WHERE setting_name IN ('entity_permissions_seeded_character', 'entity_permissions_seeded_wanted_character', 'entity_permissions_seeded_episode')")
	// Character sheets live in subA (members and guests may edit their own topics there) and in
	// subB, where members were given edit-others. No wanted character or scene topics exist.
	f.addCharacter(t, f.subA, f.member, "Erzulie")
	f.addCharacter(t, f.subB, f.admin, "Baron")
	f.grantSubforum(t, roleUser, f.subB, "subforum_edit_others_topic")
	// A subforum without character sheets does not count.
	f.grantSubforum(t, roleAdmin, f.subPrivate, "subforum_edit_others_topic")

	if err := Services.InitEntityPermissions(f.db); err != nil {
		t.Fatalf("InitEntityPermissions: %v", err)
	}
	checks := []struct {
		name               string
		role               int
		entityType, action string
		scope              string
		want               int
	}{
		{"edit-own on a sheet subforum", roleUser, "character", "edit_sheet", "own", 1},
		{"guests held edit-own there too", roleGuest, "character", "edit_sheet", "own", 1},
		{"edit-others on a sheet subforum", roleUser, "character", "edit_sheet", "all", 1},
		{"default replaced by the holders", roleAdmin, "character", "edit_sheet", "all", 0},
		{"actions without a legacy key keep defaults", roleAdmin, "character", "accept", "all", 1},
		{"no wanted topics: defaults", roleUser, "wanted_character", "edit", "own", 1},
		{"no wanted topics: guests get nothing", roleGuest, "wanted_character", "edit", "own", 0},
		{"no scene topics: admin default kept", roleAdmin, "episode", "edit_header", "all", 1},
	}
	for _, c := range checks {
		if got := roleGrantCount(t, f, c.role, c.entityType, c.action, c.scope); got != c.want {
			t.Errorf("%s: role %d %s %s %s: %d grants, want %d", c.name, c.role, c.entityType, c.action, c.scope, got, c.want)
		}
	}
	// Subforum permissions still govern general topics, so they stay.
	if n := f.count(t, "SELECT COUNT(*) FROM role_permission WHERE type = 1 AND permission = ?", fmt.Sprintf("subforum_edit_others_topic:%d", f.subB)); n != 1 {
		t.Errorf("subforum permission rows = %d, want 1", n)
	}
}
