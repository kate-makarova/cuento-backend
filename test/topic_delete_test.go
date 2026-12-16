package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/EventHandlers"
	"cuento-backend/src/Events"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

type subforumGrant struct {
	role     int
	subforum func(f *fixture) int
	perms    []string
}

func (f *fixture) applyGrants(t *testing.T, grants []subforumGrant) {
	t.Helper()
	for _, g := range grants {
		f.grantSubforum(t, g.role, g.subforum(f), g.perms...)
	}
}

func (f *fixture) topicStatus(t *testing.T, topicID int) (Entities.TopicStatus, sql.NullInt64) {
	t.Helper()
	var status Entities.TopicStatus
	var subforumID sql.NullInt64
	if err := f.db.QueryRow("SELECT status, subforum_id FROM topics WHERE id = ?", topicID).Scan(&status, &subforumID); err != nil {
		t.Fatalf("reading topic %d: %v", topicID, err)
	}
	return status, subforumID
}

func (f *fixture) postDeleted(t *testing.T, postID int) bool {
	t.Helper()
	return f.count(t, "SELECT COALESCE(is_deleted, 0) FROM posts WHERE id = ?", postID) == 1
}

func TestDeleteTopic_Access(t *testing.T) {
	subA := func(f *fixture) int { return f.subA }
	subB := func(f *fixture) int { return f.subB }
	subPrivate := func(f *fixture) int { return f.subPrivate }
	member := func(f *fixture) int { return f.member }
	admin := func(f *fixture) int { return f.admin }
	guest := func(f *fixture) int { return f.guestUser }
	nobody := func(f *fixture) int { return 0 }
	own := []string{"subforum_delete_topic"}
	others := []string{"subforum_delete_others_topic"}

	tests := []struct {
		name     string
		subforum func(f *fixture) int
		listed   bool // add the deleter to private_subforum_users
		author   func(f *fixture) int
		deleter  func(f *fixture) int
		grants   []subforumGrant
		want     int
	}{
		{"unauthenticated", subA, false, member, nobody, []subforumGrant{{roleUser, subA, own}}, http.StatusUnauthorized},
		{"subforum permission but guest role only", subA, false, guest, guest, []subforumGrant{{roleGuest, subA, own}}, http.StatusForbidden},
		{"author with role but no subforum permission", subA, false, member, member, nil, http.StatusForbidden},
		{"author with permission for a different subforum", subA, false, member, member, []subforumGrant{{roleUser, subB, own}}, http.StatusForbidden},
		{"author with delete-own permission", subA, false, member, member, []subforumGrant{{roleUser, subA, own}}, http.StatusOK},
		{"author with only delete-others permission", subA, false, member, member, []subforumGrant{{roleUser, subA, others}}, http.StatusOK},
		{"someone else's topic with only delete-own permission", subA, false, admin, member, []subforumGrant{{roleUser, subA, own}}, http.StatusForbidden},
		{"someone else's topic with delete-others permission", subA, false, admin, member, []subforumGrant{{roleUser, subA, others}}, http.StatusOK},
		{"moderator with delete-others permission for a different subforum", subA, false, member, admin, []subforumGrant{{roleAdmin, subB, others}}, http.StatusForbidden},
		{"author not listed on private subforum", subPrivate, false, member, member, []subforumGrant{{roleUser, subPrivate, own}}, http.StatusForbidden},
		{"author listed on private subforum", subPrivate, true, member, member, nil, http.StatusOK},
		{"listed member deleting someone else's topic on private subforum", subPrivate, true, admin, member, nil, http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.applyGrants(t, tt.grants)
			sub := tt.subforum(f)
			topicID := f.addTopic(t, sub, tt.author(f), Entities.GeneralTopic, "Crossroads")
			f.addPost(t, topicID, tt.author(f), "Opening")
			deleter := tt.deleter(f)
			if tt.listed {
				f.exec(t, "INSERT INTO private_subforum_users (subforum_id, user_id) VALUES (?, ?)", sub, deleter)
			}

			w := f.do(t, "POST", fmt.Sprintf("/topic/delete/%d", topicID), deleter, nil)
			expectStatus(t, w, tt.want)

			status, subforumID := f.topicStatus(t, topicID)
			if tt.want == http.StatusOK {
				if status != Entities.DeletedTopic || subforumID.Valid {
					t.Errorf("expected deleted topic without subforum, got status %d subforum %v", status, subforumID)
				}
				var body struct {
					SubforumID int `json:"subforum_id"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.SubforumID != sub {
					t.Errorf("expected subforum_id %d in response, got %s", sub, w.Body.String())
				}
			} else if status == Entities.DeletedTopic {
				t.Errorf("topic was deleted despite status %d", tt.want)
			}
		})
	}
}

func TestDeleteTopic_NotFound(t *testing.T) {
	f := newFixture(t)
	f.grantSubforum(t, roleUser, f.subA, "subforum_delete_topic")
	deletedID := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Gone")
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deletedID)

	tests := []struct {
		name string
		path string
		want int
	}{
		{"missing topic", "/topic/delete/999", http.StatusNotFound},
		{"already deleted topic", fmt.Sprintf("/topic/delete/%d", deletedID), http.StatusNotFound},
		{"invalid id", "/topic/delete/abc", http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectStatus(t, f.do(t, "POST", tt.path, f.member, nil), tt.want)
		})
	}
}

func TestDeleteTopic_HiddenAfterDelete(t *testing.T) {
	f := newFixture(t)
	f.grantSubforum(t, roleUser, f.subA, "subforum_delete_topic")
	topicID := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Crossroads")
	f.addPost(t, topicID, f.member, "Opening")

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/topic/delete/%d", topicID), f.member, nil), http.StatusOK)
	expectStatus(t, f.do(t, "GET", fmt.Sprintf("/topic/get/%d", topicID), f.member, nil), http.StatusNotFound)
	expectStatus(t, f.do(t, "GET", fmt.Sprintf("/topic-posts/%d", topicID), f.member, nil), http.StatusNotFound)
}

func TestGetTopic_CanDelete(t *testing.T) {
	tests := []struct {
		name   string
		author func(f *fixture) int
		viewer func(f *fixture) int
		perms  []string // granted to roleUser on subA
		want   bool
	}{
		{"anonymous", func(f *fixture) int { return f.member }, func(f *fixture) int { return 0 }, []string{"subforum_delete_topic"}, false},
		{"author without permission", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.member }, nil, false},
		{"author with delete-own", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.member }, []string{"subforum_delete_topic"}, true},
		{"other user with delete-own", func(f *fixture) int { return f.admin }, func(f *fixture) int { return f.member }, []string{"subforum_delete_topic"}, false},
		{"other user with delete-others", func(f *fixture) int { return f.admin }, func(f *fixture) int { return f.member }, []string{"subforum_delete_others_topic"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.grantSubforum(t, roleUser, f.subA, tt.perms...)
			topicID := f.addTopic(t, f.subA, tt.author(f), Entities.GeneralTopic, "Crossroads")

			w := f.do(t, "GET", fmt.Sprintf("/topic/get/%d", topicID), tt.viewer(f), nil)
			expectStatus(t, w, http.StatusOK)
			var topic Entities.Topic
			if err := json.Unmarshal(w.Body.Bytes(), &topic); err != nil {
				t.Fatalf("decoding topic: %v", err)
			}
			got := topic.CanDelete != nil && *topic.CanDelete
			if got != tt.want {
				t.Errorf("expected can_delete %v, got %v", tt.want, got)
			}
		})
	}
}

// Topic deletion events are recorded so the test can check what DeleteTopics publishes.
var (
	registerDeleteRecorder sync.Once
	deleteRecordMu         sync.Mutex
	recordedTopicDeletes   []Events.TopicsDeletedEvent
	recordedEpisodeDeletes []Events.EpisodeTopicsDeletedEvent
)

func recordDeleteEvents(t *testing.T) {
	t.Helper()
	registerDeleteRecorder.Do(func() {
		Events.Subscribe(Events.TopicsDeleted, func(_ *sql.DB, data Events.EventData) {
			if e, ok := data.(Events.TopicsDeletedEvent); ok {
				deleteRecordMu.Lock()
				recordedTopicDeletes = append(recordedTopicDeletes, e)
				deleteRecordMu.Unlock()
			}
		})
		Events.Subscribe(Events.EpisodeTopicsDeleted, func(_ *sql.DB, data Events.EventData) {
			if e, ok := data.(Events.EpisodeTopicsDeletedEvent); ok {
				deleteRecordMu.Lock()
				recordedEpisodeDeletes = append(recordedEpisodeDeletes, e)
				deleteRecordMu.Unlock()
			}
		})
	})
	deleteRecordMu.Lock()
	recordedTopicDeletes, recordedEpisodeDeletes = nil, nil
	deleteRecordMu.Unlock()
}

func waitForDeleteEvents(wantTopics, wantEpisodes int) ([]Events.TopicsDeletedEvent, []Events.EpisodeTopicsDeletedEvent) {
	deadline := time.Now().Add(2 * time.Second)
	for {
		deleteRecordMu.Lock()
		topics := append([]Events.TopicsDeletedEvent{}, recordedTopicDeletes...)
		episodes := append([]Events.EpisodeTopicsDeletedEvent{}, recordedEpisodeDeletes...)
		deleteRecordMu.Unlock()
		if (len(topics) >= wantTopics && len(episodes) >= wantEpisodes) || time.Now().After(deadline) {
			return topics, episodes
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDeleteTopics_Service(t *testing.T) {
	t.Run("general and scene topics", func(t *testing.T) {
		f := newFixture(t)
		recordDeleteEvents(t)
		general := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "General")
		scene := f.addTopic(t, f.subB, f.member, Entities.EpisodeTopic, "Scene")
		episodeID := f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, 'Scene')", scene)
		untouched := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Untouched")

		deleted, err := Services.DeleteTopics(f.db, []int{general, scene})
		if err != nil {
			t.Fatalf("DeleteTopics: %v", err)
		}
		if deleted != 2 {
			t.Errorf("expected 2 deleted, got %d", deleted)
		}
		for _, id := range []int{general, scene} {
			if status, sf := f.topicStatus(t, id); status != Entities.DeletedTopic || sf.Valid {
				t.Errorf("topic %d: expected deleted without subforum, got status %d subforum %v", id, status, sf)
			}
		}
		if status, _ := f.topicStatus(t, untouched); status != Entities.ActiveTopic {
			t.Errorf("untouched topic changed to status %d", status)
		}

		topicEvents, episodeEvents := waitForDeleteEvents(1, 1)
		if len(topicEvents) != 1 || len(topicEvents[0].SubforumIDs) != 2 {
			t.Errorf("expected one TopicsDeleted event with 2 subforums, got %+v", topicEvents)
		}
		if len(episodeEvents) != 1 || len(episodeEvents[0].EpisodeIDs) != 1 || episodeEvents[0].EpisodeIDs[0] != episodeID {
			t.Errorf("expected EpisodeTopicsDeleted for episode %d, got %+v", episodeID, episodeEvents)
		}
	})

	t.Run("empty list", func(t *testing.T) {
		f := newFixture(t)
		deleted, err := Services.DeleteTopics(f.db, nil)
		if err != nil || deleted != 0 {
			t.Errorf("expected 0 and no error, got %d, %v", deleted, err)
		}
	})
}

func TestBatchDeleteTopics(t *testing.T) {
	tests := []struct {
		name string
		user func(f *fixture) int
		want int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"member role", func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"admin", func(f *fixture) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			a := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "A")
			b := f.addTopic(t, f.subB, f.member, Entities.GeneralTopic, "B")

			w := f.do(t, "POST", "/admin/topics/delete", tt.user(f), map[string][]int{"topic_ids": {a, b}})
			expectStatus(t, w, tt.want)

			wantStatus := Entities.ActiveTopic
			if tt.want == http.StatusOK {
				wantStatus = Entities.DeletedTopic
				var body struct {
					Deleted int `json:"deleted"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Deleted != 2 {
					t.Errorf("expected deleted 2, got %s", w.Body.String())
				}
			}
			for _, id := range []int{a, b} {
				if status, _ := f.topicStatus(t, id); status != wantStatus {
					t.Errorf("topic %d: expected status %d, got %d", id, wantStatus, status)
				}
			}
		})
	}
}

func TestDeletePost_Access(t *testing.T) {
	subA := func(f *fixture) int { return f.subA }
	subB := func(f *fixture) int { return f.subB }
	member := func(f *fixture) int { return f.member }
	admin := func(f *fixture) int { return f.admin }
	guest := func(f *fixture) int { return f.guestUser }
	own := []string{"subforum_delete_own_post"}
	others := []string{"subforum_delete_others_post"}

	tests := []struct {
		name     string
		subforum func(f *fixture) int
		author   func(f *fixture) int
		deleter  func(f *fixture) int
		grants   []subforumGrant
		want     int
	}{
		{"unauthenticated", subA, member, func(f *fixture) int { return 0 }, []subforumGrant{{roleUser, subA, own}}, http.StatusUnauthorized},
		{"subforum permission but guest role only", subA, guest, guest, []subforumGrant{{roleGuest, subA, own}}, http.StatusForbidden},
		{"author without subforum permission", subA, member, member, nil, http.StatusForbidden},
		{"author with permission for a different subforum", subA, member, member, []subforumGrant{{roleUser, subB, own}}, http.StatusForbidden},
		{"author with delete-own permission", subA, member, member, []subforumGrant{{roleUser, subA, own}}, http.StatusOK},
		{"someone else's post with delete-own only", subA, admin, member, []subforumGrant{{roleUser, subA, own}}, http.StatusForbidden},
		{"someone else's post with delete-others", subA, admin, member, []subforumGrant{{roleUser, subA, others}}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.applyGrants(t, tt.grants)
			topicID := f.addTopic(t, tt.subforum(f), f.admin, Entities.GeneralTopic, "Crossroads")
			f.addPost(t, topicID, f.admin, "Opening")
			replyID := f.addPost(t, topicID, tt.author(f), "Reply")

			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/post/delete/%d", replyID), tt.deleter(f), nil), tt.want)
			if got := f.postDeleted(t, replyID); got != (tt.want == http.StatusOK) {
				t.Errorf("expected deleted=%v, got %v", tt.want == http.StatusOK, got)
			}
		})
	}
}

func TestDeletePost_OpeningPost(t *testing.T) {
	everyPostPerm := []string{"subforum_delete_own_post", "subforum_delete_others_post"}
	tests := []struct {
		name      string
		topicType Entities.TopicType
		target    int // index of the post to delete: 0 = first, 1 = second
		deleter   func(f *fixture) int
		want      int
	}{
		{"author deletes opening post of general topic", Entities.GeneralTopic, 0, func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"moderator deletes opening post of general topic", Entities.GeneralTopic, 0, func(f *fixture) int { return f.admin }, http.StatusForbidden},
		{"author deletes opening post of lore topic", Entities.LoreTopic, 0, func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"reply in general topic is deletable", Entities.GeneralTopic, 1, func(f *fixture) int { return f.member }, http.StatusOK},
		{"first post of a scene is deletable", Entities.EpisodeTopic, 0, func(f *fixture) int { return f.member }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.grantSubforum(t, roleUser, f.subA, everyPostPerm...)
			f.grantSubforum(t, roleAdmin, f.subA, everyPostPerm...)
			topicID := f.addTopic(t, f.subA, f.member, tt.topicType, "Crossroads")
			posts := []int{f.addPost(t, topicID, f.member, "First"), f.addPost(t, topicID, f.member, "Second")}

			target := posts[tt.target]
			expectStatus(t, f.do(t, "POST", fmt.Sprintf("/post/delete/%d", target), tt.deleter(f), nil), tt.want)
			if got := f.postDeleted(t, target); got != (tt.want == http.StatusOK) {
				t.Errorf("expected deleted=%v, got %v", tt.want == http.StatusOK, got)
			}
		})
	}
}

func TestDeletePost_NotFound(t *testing.T) {
	f := newFixture(t)
	expectStatus(t, f.do(t, "POST", "/post/delete/999", f.member, nil), http.StatusNotFound)
}

// Every post list marks the opening post of a general topic as not deletable and replies as deletable.
func TestPostLists_OpeningPostNotDeletable(t *testing.T) {
	f := newFixture(t)
	f.grantSubforum(t, roleUser, f.subA, "subforum_delete_own_post")
	characterID, _ := f.addCharacter(t, f.subA, f.member, "Alba")
	var profileID int
	if err := f.db.QueryRow("SELECT id FROM character_profile_base WHERE character_id = ?", characterID).Scan(&profileID); err != nil {
		t.Fatalf("reading profile: %v", err)
	}
	topicID := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Crossroads")
	opening := f.insert(t, "INSERT INTO posts (topic_id, author_user_id, content, use_character_profile, character_profile_id) VALUES (?, ?, 'Opening', 1, ?)", topicID, f.member, profileID)
	reply := f.insert(t, "INSERT INTO posts (topic_id, author_user_id, content, use_character_profile, character_profile_id) VALUES (?, ?, 'Reply', 1, ?)", topicID, f.member, profileID)

	paths := map[string]string{
		"topic posts":     fmt.Sprintf("/topic-posts/%d", topicID),
		"user posts":      fmt.Sprintf("/user-posts/%d", f.member),
		"character posts": fmt.Sprintf("/character-posts/%d", characterID),
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			w := f.do(t, "GET", path, f.member, nil)
			expectStatus(t, w, http.StatusOK)
			var body struct {
				Posts []Entities.Post `json:"posts"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("decoding posts: %v", err)
			}
			want := map[int]bool{opening: false, reply: true}
			seen := 0
			for _, p := range body.Posts {
				expected, ok := want[p.Id]
				if !ok {
					continue
				}
				seen++
				got := p.CanDelete != nil && *p.CanDelete
				if got != expected {
					t.Errorf("post %d: expected can_delete %v, got %v", p.Id, expected, got)
				}
			}
			if seen != 2 {
				t.Errorf("expected both posts in the list, saw %d", seen)
			}
		})
	}
}

func TestMarkTopicPostsDeleted(t *testing.T) {
	f := newFixture(t)
	deleted := f.addTopic(t, f.subA, f.member, Entities.EpisodeTopic, "Deleted scene")
	deletedPosts := []int{f.addPost(t, deleted, f.member, "One"), f.addPost(t, deleted, f.admin, "Two")}
	alreadyDeleted := f.addPost(t, deleted, f.member, "Removed earlier")
	f.exec(t, "UPDATE posts SET is_deleted = 1 WHERE id = ?", alreadyDeleted)
	f.exec(t, "UPDATE topics SET status = ?, subforum_id = NULL WHERE id = ?", Entities.DeletedTopic, deleted)

	// Passed in by mistake while still live: must not be touched.
	live := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Live")
	livePost := f.addPost(t, live, f.member, "Still here")
	other := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Other")
	otherPost := f.addPost(t, other, f.member, "Unrelated")

	marked, err := EventHandlers.MarkTopicPostsDeleted(f.db, []int{deleted, live})
	if err != nil {
		t.Fatalf("MarkTopicPostsDeleted: %v", err)
	}
	if marked != 2 {
		t.Errorf("expected 2 posts marked, got %d", marked)
	}

	tests := []struct {
		name   string
		postID int
		want   bool
	}{
		{"first post of deleted topic", deletedPosts[0], true},
		{"other author's post in deleted topic", deletedPosts[1], true},
		{"post deleted earlier stays deleted", alreadyDeleted, true},
		{"post of a live topic in the list", livePost, false},
		{"post of a topic not in the list", otherPost, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := f.postDeleted(t, tt.postID); got != tt.want {
				t.Errorf("post %d: expected deleted=%v, got %v", tt.postID, tt.want, got)
			}
		})
	}

	t.Run("second run is a no-op", func(t *testing.T) {
		again, err := EventHandlers.MarkTopicPostsDeleted(f.db, []int{deleted})
		if err != nil || again != 0 {
			t.Errorf("expected 0 and no error, got %d, %v", again, err)
		}
	})

	t.Run("empty list", func(t *testing.T) {
		n, err := EventHandlers.MarkTopicPostsDeleted(f.db, nil)
		if err != nil || n != 0 {
			t.Errorf("expected 0 and no error, got %d, %v", n, err)
		}
	})
}

// After the API delete and the handler, queries that filter only by is_deleted skip the topic's posts.
func TestDeleteTopic_PostsHiddenFromPostOnlyQueries(t *testing.T) {
	f := newFixture(t)
	f.grantSubforum(t, roleUser, f.subA, "subforum_delete_topic")
	topicID := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Crossroads")
	f.addPost(t, topicID, f.member, "Opening")
	f.addPost(t, topicID, f.member, "Reply")

	expectStatus(t, f.do(t, "POST", fmt.Sprintf("/topic/delete/%d", topicID), f.member, nil), http.StatusOK)
	if _, err := EventHandlers.MarkTopicPostsDeleted(f.db, []int{topicID}); err != nil {
		t.Fatalf("MarkTopicPostsDeleted: %v", err)
	}

	if n := f.count(t, "SELECT COUNT(*) FROM posts WHERE topic_id = ? AND COALESCE(is_deleted, 0) != 1", topicID); n != 0 {
		t.Errorf("expected no live posts in deleted topic, got %d", n)
	}
}

func (f *fixture) wantedDeleted(t *testing.T, wantedID int) bool {
	t.Helper()
	return f.count(t, "SELECT COALESCE(is_deleted, 0) FROM wanted_character_base WHERE id = ?", wantedID) == 1
}

func TestDeleteTopics_CountsAndWanted(t *testing.T) {
	f := newFixture(t)
	recordDeleteEvents(t)
	general := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "General")
	f.addPost(t, general, f.member, "live")
	gone := f.addPost(t, general, f.member, "already deleted")
	f.exec(t, "UPDATE posts SET is_deleted = 1 WHERE id = ?", gone)
	scene := f.addTopic(t, f.subB, f.member, Entities.EpisodeTopic, "Scene")
	f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, 'Scene')", scene)
	f.addPost(t, scene, f.member, "scene 1")
	f.addPost(t, scene, f.member, "scene 2")
	_, activeSheet := f.addCharacter(t, f.subA, f.member, "Hero")
	pending, pendingSheet := f.addCharacter(t, f.subA, f.member, "Newcomer")
	f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.PendingCharacter, pending)
	_, keptSheet := f.addCharacter(t, f.subA, f.member, "Kept")
	wanted, wantedTopic := f.addWantedCharacter(t, f.subA, f.member, "Wanted", Entities.ActiveWantedCharacter)
	keptWanted, _ := f.addWantedCharacter(t, f.subA, f.member, "Kept wanted", Entities.ActiveWantedCharacter)

	deleted, err := Services.DeleteTopics(f.db, []int{general, scene, activeSheet, pendingSheet, wantedTopic})
	if err != nil {
		t.Fatalf("DeleteTopics: %v", err)
	}
	if deleted != 5 {
		t.Errorf("expected 5 deleted, got %d", deleted)
	}

	topicEvents, _ := waitForDeleteEvents(1, 1)
	if len(topicEvents) != 1 {
		t.Fatalf("expected one TopicsDeleted event, got %+v", topicEvents)
	}
	e := topicEvents[0]
	if len(e.TopicIDs) != 5 || e.PostCount != 3 || e.EpisodePostCount != 2 || e.CharacterCount != 2 || e.ActiveCharacterCount != 1 {
		t.Errorf("expected 5 topics, 3 posts (2 scene), 2 characters (1 active), got %+v", e)
	}
	if !f.wantedDeleted(t, wanted) {
		t.Errorf("wanted character %d of the deleted topic is not marked deleted", wanted)
	}
	if f.wantedDeleted(t, keptWanted) {
		t.Errorf("wanted character %d of a live topic was marked deleted", keptWanted)
	}
	if status, _ := f.topicStatus(t, keptSheet); status != Entities.ActiveTopic {
		t.Errorf("untouched sheet topic changed to status %d", status)
	}
}

// Deleting a topic again used to publish its events again, so scene totals dropped twice.
func TestDeleteTopics_SkipsAlreadyDeleted(t *testing.T) {
	f := newFixture(t)
	recordDeleteEvents(t)
	scene := f.addTopic(t, f.subA, f.member, Entities.EpisodeTopic, "Scene")
	f.insert(t, "INSERT INTO episode_base (topic_id, name) VALUES (?, 'Scene')", scene)
	f.addPost(t, scene, f.member, "scene post")
	if _, err := Services.DeleteTopics(f.db, []int{scene}); err != nil {
		t.Fatalf("first DeleteTopics: %v", err)
	}
	waitForDeleteEvents(1, 1)
	recordDeleteEvents(t)

	deleted, err := Services.DeleteTopics(f.db, []int{scene})
	if err != nil || deleted != 0 {
		t.Errorf("deleting a deleted topic again: expected 0 and no error, got %d, %v", deleted, err)
	}
	live := f.addTopic(t, f.subB, f.member, Entities.GeneralTopic, "Live")
	f.addPost(t, live, f.member, "chat")
	deleted, err = Services.DeleteTopics(f.db, []int{scene, live})
	if err != nil || deleted != 1 {
		t.Errorf("mixed delete: expected 1 and no error, got %d, %v", deleted, err)
	}

	topicEvents, episodeEvents := waitForDeleteEvents(1, 0)
	if len(topicEvents) != 1 || len(topicEvents[0].TopicIDs) != 1 || topicEvents[0].TopicIDs[0] != live || topicEvents[0].PostCount != 1 {
		t.Errorf("expected one TopicsDeleted event for topic %d with 1 post, got %+v", live, topicEvents)
	}
	if len(episodeEvents) != 0 {
		t.Errorf("expected no EpisodeTopicsDeleted for the already deleted scene, got %+v", episodeEvents)
	}
}

func TestCountDeletedTopics(t *testing.T) {
	stats := []string{"total_topic_number", "total_post_number", "total_episode_post_number", "total_character_number", "total_active_character_number"}
	tests := []struct {
		name  string
		start int
		event Events.TopicsDeletedEvent
		want  map[string]int
	}{
		{
			"lowers every total",
			10,
			Events.TopicsDeletedEvent{TopicIDs: []int{1, 2, 3}, PostCount: 5, EpisodePostCount: 2, CharacterCount: 2, ActiveCharacterCount: 1},
			map[string]int{"total_topic_number": 7, "total_post_number": 5, "total_episode_post_number": 8, "total_character_number": 8, "total_active_character_number": 9},
		},
		{
			"never below zero",
			1,
			Events.TopicsDeletedEvent{TopicIDs: []int{1, 2}, PostCount: 4, EpisodePostCount: 3, CharacterCount: 2, ActiveCharacterCount: 2},
			map[string]int{"total_topic_number": 0, "total_post_number": 0, "total_episode_post_number": 0, "total_character_number": 0, "total_active_character_number": 0},
		},
		{
			"nothing to lower",
			4,
			Events.TopicsDeletedEvent{TopicIDs: []int{1}},
			map[string]int{"total_topic_number": 3, "total_post_number": 4, "total_episode_post_number": 4, "total_character_number": 4, "total_active_character_number": 4},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			for _, name := range stats {
				f.exec(t, "INSERT INTO global_stats (stat_name, stat_value) VALUES (?, ?) ON DUPLICATE KEY UPDATE stat_value = VALUES(stat_value)", name, tt.start)
			}
			f.exec(t, "INSERT INTO global_stats (stat_name, stat_value) VALUES ('total_user_number', 50) ON DUPLICATE KEY UPDATE stat_value = 50")

			if err := EventHandlers.CountDeletedTopics(f.db, tt.event); err != nil {
				t.Fatalf("CountDeletedTopics: %v", err)
			}
			for name, want := range tt.want {
				if got := f.globalStat(t, name); got != want {
					t.Errorf("%s = %d, want %d", name, got, want)
				}
			}
			if got := f.globalStat(t, "total_user_number"); got != 50 {
				t.Errorf("total_user_number changed to %d", got)
			}
		})
	}
}

func TestGetWantedFactionTree_HidesDeletedWantedTopics(t *testing.T) {
	f := newFixture(t)
	faction := f.addFaction(t, "Guild", nil, 0, nil)
	wanted, wantedTopic := f.addWantedCharacter(t, f.subA, f.member, "Wanted", Entities.ActiveWantedCharacter)
	claim := f.insert(t, "INSERT INTO character_claim (name, is_claimed) VALUES ('Wanted', false)")
	f.exec(t, "INSERT INTO character_claim_faction (character_claim_id, faction_id) VALUES (?, ?)", claim, faction)
	f.exec(t, "UPDATE wanted_character_base SET character_claim_id = ? WHERE id = ?", claim, wanted)

	tree, err := Services.GetWantedFactionTree(f.db)
	if err != nil || len(tree) != 1 || tree[0].Id != faction {
		t.Fatalf("before delete: expected faction %d, got %+v, %v", faction, tree, err)
	}
	if _, err := Services.DeleteTopics(f.db, []int{wantedTopic}); err != nil {
		t.Fatalf("DeleteTopics: %v", err)
	}
	tree, err = Services.GetWantedFactionTree(f.db)
	if err != nil || len(tree) != 0 {
		t.Errorf("after delete: expected no factions, got %+v, %v", tree, err)
	}
}
