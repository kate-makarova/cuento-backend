package test

import (
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"net/http"
	"reflect"
	"strconv"
	"testing"
)

func visibleSetFor(t *testing.T, f *fixture, userID int) map[int]bool {
	t.Helper()
	ids, err := Services.GetVisibleSubforums(userID, "subforum_read", f.db)
	if err != nil {
		t.Fatalf("visible subforums: %v", err)
	}
	set := make(map[int]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func strIDs(ids ...int) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.Itoa(id)
	}
	return out
}

func TestVisibleSearchIDs_PostBuckets(t *testing.T) {
	f := newFixture(t)
	buckets := []struct {
		bucket    string
		topicType Entities.TopicType
	}{
		{Services.SonicBucketGamePosts, Entities.EpisodeTopic},
		{Services.SonicBucketGeneralPosts, Entities.GeneralTopic},
		{Services.SonicBucketLorePosts, Entities.LoreTopic},
	}
	for _, b := range buckets {
		t.Run(b.bucket, func(t *testing.T) {
			topicA := f.addTopic(t, f.subA, f.member, b.topicType, "A")
			topicB := f.addTopic(t, f.subB, f.admin, b.topicType, "B")
			topicPriv := f.addTopic(t, f.subPrivate, f.admin, b.topicType, "Private")
			byMember := f.addPost(t, topicA, f.member, "word")
			byAdminInA := f.addPost(t, topicA, f.admin, "word")
			inB := f.addPost(t, topicB, f.admin, "word")
			inPrivate := f.addPost(t, topicPriv, f.admin, "word")
			const gone = 999999

			sonicOrder := strIDs(inB, byAdminInA, inPrivate, gone, byMember)
			memberSet := visibleSetFor(t, f, f.member)
			adminSet := visibleSetFor(t, f, f.admin)
			guestSet := visibleSetFor(t, f, f.guestUser)
			noRoleSet := visibleSetFor(t, f, f.noRole)

			tests := []struct {
				name             string
				visible          map[int]bool
				subforum, author int
				want             []string
			}{
				{"member sees only subA, in Sonic order", memberSet, 0, 0, strIDs(byAdminInA, byMember)},
				{"author filter", memberSet, 0, f.member, strIDs(byMember)},
				{"subforum filter on a hidden subforum", memberSet, f.subB, 0, []string{}},
				{"admin with subforum filter", adminSet, f.subB, 0, strIDs(inB)},
				{"guest role with subA permission", guestSet, 0, 0, strIDs(byAdminInA, byMember)},
				{"no role falls back to the guest role", noRoleSet, 0, 0, strIDs(byAdminInA, byMember)},
			}
			for _, tc := range tests {
				got, err := Controllers.VisibleSearchIDs(b.bucket, sonicOrder, tc.subforum, tc.author, tc.visible, f.db)
				if err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
				}
			}
		})
	}
}

func TestVisibleSearchIDs_EntityBuckets(t *testing.T) {
	f := newFixture(t)
	memberSet := visibleSetFor(t, f, f.member)

	charA, _ := f.addCharacter(t, f.subA, f.member, "Alice")
	charB, _ := f.addCharacter(t, f.subB, f.admin, "Bob")

	wantedTopicA := f.addTopic(t, f.subA, f.member, Entities.WantedCharacterTopic, "Wanted A")
	wantedTopicB := f.addTopic(t, f.subB, f.admin, Entities.WantedCharacterTopic, "Wanted B")
	wantedA := f.insert(t, "INSERT INTO wanted_character_base (name, author_user_id, topic_id) VALUES ('WA', ?, ?)", f.member, wantedTopicA)
	wantedB := f.insert(t, "INSERT INTO wanted_character_base (name, author_user_id, topic_id) VALUES ('WB', ?, ?)", f.admin, wantedTopicB)

	episodeTopicA := f.addTopic(t, f.subA, f.member, Entities.EpisodeTopic, "Scene A")
	episodeTopicB := f.addTopic(t, f.subB, f.admin, Entities.EpisodeTopic, "Scene B")
	episodeA := f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, 'Scene A')", episodeTopicA)
	episodeB := f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, 'Scene B')", episodeTopicB)

	tests := []struct {
		bucket       string
		visible, hid int
		author       int
		wantByAuthor []string
	}{
		{Services.SonicBucketCharacters, charA, charB, f.member, strIDs(charA)},
		{Services.SonicBucketWantedPosts, wantedA, wantedB, f.member, strIDs(wantedA)},
		// Episodes have no author, so an author filter matches nothing.
		{Services.SonicBucketEpisodes, episodeA, episodeB, f.member, []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.bucket, func(t *testing.T) {
			ids := strIDs(tc.hid, tc.visible, 999999)
			got, err := Controllers.VisibleSearchIDs(tc.bucket, ids, 0, 0, memberSet, f.db)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if want := strIDs(tc.visible); !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
			got, err = Controllers.VisibleSearchIDs(tc.bucket, ids, 0, tc.author, memberSet, f.db)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.wantByAuthor) {
				t.Errorf("author filter: got %v, want %v", got, tc.wantByAuthor)
			}
		})
	}
}

// Sonic is not part of the test setup, so an authorized call stops at 503.
func TestSonicAdminEndpoints_Permissions(t *testing.T) {
	f := newFixture(t)
	for _, action := range []string{"rebuild", "catchup"} {
		path := "/admin/sonic/" + action + "/" + Services.SonicBucketGamePosts
		tests := []struct {
			name   string
			path   string
			userID int
			want   int
		}{
			{"unauthenticated", path, 0, http.StatusUnauthorized},
			{"guest role", path, f.guestUser, http.StatusForbidden},
			{"member role", path, f.member, http.StatusForbidden},
			{"admin, Sonic unavailable", path, f.admin, http.StatusServiceUnavailable},
			{"admin, unknown bucket", "/admin/sonic/" + action + "/nope", f.admin, http.StatusBadRequest},
		}
		for _, tc := range tests {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				expectStatus(t, f.do(t, http.MethodPost, tc.path, tc.userID, nil), tc.want)
			})
		}
	}
}
