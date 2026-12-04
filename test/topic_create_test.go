package test

import (
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"cuento-backend/src/EventHandlers"
	"cuento-backend/src/Events"
	"database/sql"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"
)

// Events.Subscribe is global and handlers run in goroutines, so the events a request publishes are
// recorded here and the real handler functions are then run on them synchronously.
var (
	registerEventRecorder sync.Once
	recordedMu            sync.Mutex
	recordedTopics        []Events.TopicCreatedEvent
	recordedPosts         []Events.PostCreatedEvent
)

func recordEvents(t *testing.T) {
	t.Helper()
	registerEventRecorder.Do(func() {
		Events.Subscribe(Events.TopicCreated, func(_ *sql.DB, data Events.EventData) {
			if e, ok := data.(Events.TopicCreatedEvent); ok {
				recordedMu.Lock()
				recordedTopics = append(recordedTopics, e)
				recordedMu.Unlock()
			}
		})
		Events.Subscribe(Events.PostCreated, func(_ *sql.DB, data Events.EventData) {
			if e, ok := data.(Events.PostCreatedEvent); ok {
				recordedMu.Lock()
				recordedPosts = append(recordedPosts, e)
				recordedMu.Unlock()
			}
		})
	})
	recordedMu.Lock()
	recordedTopics, recordedPosts = nil, nil
	recordedMu.Unlock()
}

// recordedEvents waits until the request's events arrive, then returns those for the topic.
func recordedEvents(t *testing.T, topicID int64, wantTopics, wantPosts int) ([]Events.TopicCreatedEvent, []Events.PostCreatedEvent) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		recordedMu.Lock()
		var topics []Events.TopicCreatedEvent
		var posts []Events.PostCreatedEvent
		for _, e := range recordedTopics {
			if e.TopicID == topicID {
				topics = append(topics, e)
			}
		}
		for _, e := range recordedPosts {
			if e.TopicID == topicID {
				posts = append(posts, e)
			}
		}
		recordedMu.Unlock()
		if (len(topics) >= wantTopics && len(posts) >= wantPosts) || time.Now().After(deadline) {
			time.Sleep(50 * time.Millisecond) // let any duplicate event arrive too
			return topics, posts
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func runPostHandlers(t *testing.T, f *fixture, e Events.PostCreatedEvent) {
	t.Helper()
	EventHandlers.CountCreatedPost(f.db, e)
	if _, _, err := EventHandlers.IncrementUserPostCount(f.db, e); err != nil {
		t.Fatalf("IncrementUserPostCount: %v", err)
	}
}

func (f *fixture) globalStat(t *testing.T, name string) int {
	t.Helper()
	return f.count(t, "SELECT stat_value FROM global_stats WHERE stat_name = ?", name)
}

// The opening post used to skip the user's post count, and the topic-created handlers counted it in
// the topic, subforum and forum totals. Now the topic event counts only the topic and the opening
// post goes through PostCreated like any reply, so everything is counted exactly once.
func TestCreateTopic_CountsOpeningPostOnce(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		body      interface{}
		topicType Entities.TopicType
	}{
		{"general topic", "/topic/create", Controllers.CreateTopicRequest{Title: "Tavern", Content: "First words"}, Entities.GeneralTopic},
		{"lore topic", "/lore-topic/create", Controllers.CreateLoreTopicRequest{Title: "Calendar", Content: "First words"}, Entities.LoreTopic},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.grantSubforum(t, roleUser, f.subA, "subforum_create_lore_topic")
			recordEvents(t)
			body := withSubforum(tt.body, f.subA)

			w := f.do(t, "POST", tt.path, f.member, body)
			expectStatus(t, w, http.StatusCreated)
			var resp struct {
				TopicID int64 `json:"topic_id"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if got := f.count(t, "SELECT type FROM topics WHERE id = ?", resp.TopicID); got != int(tt.topicType) {
				t.Fatalf("topic type = %d, want %d", got, tt.topicType)
			}
			postID := f.count(t, "SELECT id FROM posts WHERE topic_id = ?", resp.TopicID)

			topics, posts := recordedEvents(t, resp.TopicID, 1, 1)
			if len(topics) != 1 || len(posts) != 1 {
				t.Fatalf("got %d TopicCreated and %d PostCreated events, want 1 each", len(topics), len(posts))
			}
			if posts[0].Type != "post_created" || posts[0].Post.Id != postID || posts[0].Post.AuthorUserId != f.member || posts[0].SubforumID != f.subA {
				t.Errorf("PostCreated = type %q post %d author %d subforum %d, want post_created %d %d %d",
					posts[0].Type, posts[0].Post.Id, posts[0].Post.AuthorUserId, posts[0].SubforumID, postID, f.member, f.subA)
			}

			if err := EventHandlers.CountCreatedTopic(f.db, topics[0]); err != nil {
				t.Fatalf("CountCreatedTopic: %v", err)
			}
			runPostHandlers(t, f, posts[0])

			checks := []struct {
				what string
				got  int
				want int
			}{
				{"topic post_number", f.count(t, "SELECT post_number FROM topics WHERE id = ?", resp.TopicID), 1},
				{"subforum post_number", f.count(t, "SELECT post_number FROM subforums WHERE id = ?", f.subA), 1},
				{"subforum topic_number", f.count(t, "SELECT topic_number FROM subforums WHERE id = ?", f.subA), 1},
				{"subforum last_post_id", f.count(t, "SELECT last_post_id FROM subforums WHERE id = ?", f.subA), postID},
				{"global total_post_number", f.globalStat(t, "total_post_number"), 1},
				{"global total_topic_number", f.globalStat(t, "total_topic_number"), 1},
				{"author total_general_posts", f.count(t, "SELECT total_general_posts FROM users WHERE id = ?", f.member), 1},
				{"author total_posts", f.count(t, "SELECT total_posts FROM users WHERE id = ?", f.member), 0},
			}
			for _, c := range checks {
				if c.got != c.want {
					t.Errorf("%s = %d, want %d", c.what, c.got, c.want)
				}
			}
		})
	}
}

// A reply still goes through the same handlers and is counted once.
func TestCreatePost_CountsReplyOnce(t *testing.T) {
	f := newFixture(t)
	recordEvents(t)
	topicID := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Tavern")
	f.exec(t, "UPDATE topics SET post_number = 1 WHERE id = ?", topicID)

	w := f.do(t, "POST", "/post/create", f.member, Controllers.CreatePostRequest{TopicID: topicID, Content: "Reply"})
	expectStatus(t, w, http.StatusCreated)

	topics, posts := recordedEvents(t, int64(topicID), 0, 1)
	if len(topics) != 0 || len(posts) != 1 {
		t.Fatalf("got %d TopicCreated and %d PostCreated events, want 0 and 1", len(topics), len(posts))
	}
	runPostHandlers(t, f, posts[0])

	if got := f.count(t, "SELECT post_number FROM topics WHERE id = ?", topicID); got != 2 {
		t.Errorf("topic post_number = %d, want 2", got)
	}
	if got := f.globalStat(t, "total_post_number"); got != 1 {
		t.Errorf("global total_post_number = %d, want 1", got)
	}
	if got := f.count(t, "SELECT total_general_posts FROM users WHERE id = ?", f.member); got != 1 {
		t.Errorf("author total_general_posts = %d, want 1", got)
	}
}

func TestIncrementUserPostCount_ByTopicType(t *testing.T) {
	tests := []struct {
		name        string
		topicType   Entities.TopicType
		wantGame    bool
		wantGeneral int
		wantGamePos int
	}{
		{"episode post is a game post", Entities.EpisodeTopic, true, 0, 1},
		{"general post", Entities.GeneralTopic, false, 1, 0},
		{"lore post counts as general", Entities.LoreTopic, false, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			topicID := f.addTopic(t, f.subA, f.member, tt.topicType, "Topic")
			event := Events.PostCreatedEvent{Type: "post_created", TopicID: int64(topicID), SubforumID: f.subA,
				Post: Entities.Post{AuthorUserId: f.member}}

			count, isGame, err := EventHandlers.IncrementUserPostCount(f.db, event)
			if err != nil {
				t.Fatalf("IncrementUserPostCount: %v", err)
			}
			if isGame != tt.wantGame || count != 1 {
				t.Errorf("got count %d game %v, want 1 %v", count, isGame, tt.wantGame)
			}
			if got := f.count(t, "SELECT total_general_posts FROM users WHERE id = ?", f.member); got != tt.wantGeneral {
				t.Errorf("total_general_posts = %d, want %d", got, tt.wantGeneral)
			}
			if got := f.count(t, "SELECT total_posts FROM users WHERE id = ?", f.member); got != tt.wantGamePos {
				t.Errorf("total_posts = %d, want %d", got, tt.wantGamePos)
			}
		})
	}

	t.Run("missing topic is an error", func(t *testing.T) {
		f := newFixture(t)
		event := Events.PostCreatedEvent{Type: "post_created", TopicID: 999, Post: Entities.Post{AuthorUserId: f.member}}
		if _, _, err := EventHandlers.IncrementUserPostCount(f.db, event); err == nil {
			t.Error("expected an error for a missing topic")
		}
	})
}

func TestCreateTopic_Access(t *testing.T) {
	endpoints := []struct {
		path string
		body interface{}
	}{
		{"/topic/create", Controllers.CreateTopicRequest{Title: "Tavern", Content: "Hello"}},
		{"/lore-topic/create", Controllers.CreateLoreTopicRequest{Title: "Calendar", Content: "Hello"}},
	}
	cases := []struct {
		name     string
		user     func(f *fixture) int
		subforum func(f *fixture) int
		want     int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, func(f *fixture) int { return f.subA }, http.StatusUnauthorized},
		{"user without a role", func(f *fixture) int { return f.noRole }, func(f *fixture) int { return f.subA }, http.StatusForbidden},
		{"subforum permission but guest role", func(f *fixture) int { return f.guestUser }, func(f *fixture) int { return f.subA }, http.StatusForbidden},
		{"user role, permission only for another subforum", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.subB }, http.StatusForbidden},
		{"user role and subforum permission", func(f *fixture) int { return f.member }, func(f *fixture) int { return f.subA }, http.StatusCreated},
	}
	for _, ep := range endpoints {
		for _, tt := range cases {
			t.Run(ep.path+" "+tt.name, func(t *testing.T) {
				f := newFixture(t)
				f.grantSubforum(t, roleUser, f.subA, "subforum_create_lore_topic")
				f.grantSubforum(t, roleGuest, f.subA, "subforum_create_lore_topic")
				sub := tt.subforum(f)

				w := f.do(t, "POST", ep.path, tt.user(f), withSubforum(ep.body, sub))
				expectStatus(t, w, tt.want)

				wantTopics := 0
				if tt.want == http.StatusCreated {
					wantTopics = 1
				}
				if got := f.count(t, "SELECT COUNT(*) FROM topics WHERE subforum_id = ?", sub); got != wantTopics {
					t.Errorf("topics in subforum = %d, want %d", got, wantTopics)
				}
			})
		}
	}
}

func withSubforum(body interface{}, subforumID int) interface{} {
	switch b := body.(type) {
	case Controllers.CreateTopicRequest:
		b.SubforumId = subforumID
		return b
	case Controllers.CreateLoreTopicRequest:
		b.SubforumId = subforumID
		return b
	}
	panic("unknown request type")
}
