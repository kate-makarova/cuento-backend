package test

import (
	"bytes"
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"cuento-backend/src/EventHandlers"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// mentionsFor waits until want mention notifications are stored, then returns each recipient's.
func mentionsFor(t *testing.T, f *fixture, want int) map[int][]Entities.NotificationMention {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for f.count(t, "SELECT COUNT(*) FROM notifications WHERE type = 'mention'") < want && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // let any extra notification arrive too

	rows, err := f.db.Query("SELECT user_id, data FROM notifications WHERE type = 'mention'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[int][]Entities.NotificationMention{}
	for rows.Next() {
		var userID int
		var data string
		if err := rows.Scan(&userID, &data); err != nil {
			t.Fatal(err)
		}
		var m Entities.NotificationMention
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatalf("decoding mention: %v", err)
		}
		got[userID] = append(got[userID], m)
	}
	return got
}

// Mentions in a topic's opening post used to notify nobody: only replies ran the mention code.
func TestMentions_NotifyFromOpeningPostAndReply(t *testing.T) {
	tests := []struct {
		name string
		send func(t *testing.T, f *fixture, content string) (topicID int)
	}{
		{"opening post of a new topic", func(t *testing.T, f *fixture, content string) int {
			w := f.do(t, "POST", "/topic/create", f.member, Controllers.CreateTopicRequest{SubforumId: f.subA, Title: "Tavern", Content: content})
			expectStatus(t, w, http.StatusCreated)
			var resp struct {
				TopicID int `json:"topic_id"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			return resp.TopicID
		}},
		{"opening post of a new lore topic", func(t *testing.T, f *fixture, content string) int {
			f.grantSubforum(t, roleUser, f.subA, "subforum_create_lore_topic")
			w := f.do(t, "POST", "/lore-topic/create", f.member, Controllers.CreateLoreTopicRequest{SubforumId: f.subA, Title: "Tavern", Content: content})
			expectStatus(t, w, http.StatusCreated)
			var resp struct {
				TopicID int `json:"topic_id"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			return resp.TopicID
		}},
		{"external app post", func(t *testing.T, f *fixture, content string) int {
			topicID := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Tavern")
			appID := f.insert(t, "INSERT INTO external_apps (name, api_key, status, user_id) VALUES ('Bot', 'test-key', TRUE, ?)", f.member)
			f.exec(t, "INSERT INTO external_app_permissions (external_app_id, subforum_id, permission) VALUES (?, ?, ?)",
				appID, f.subA, string(Entities.ExternalAppPermissionPost))
			raw, err := json.Marshal(map[string]interface{}{"topic_id": topicID, "content": content})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("POST", "/external-app/post", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Api-Key", "test-key")
			w := httptest.NewRecorder()
			newTestRouter(f.db).ServeHTTP(w, req)
			expectStatus(t, w, http.StatusCreated)
			return topicID
		}},
		{"reply", func(t *testing.T, f *fixture, content string) int {
			topicID := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Tavern")
			w := f.do(t, "POST", "/post/create", f.member, Controllers.CreatePostRequest{TopicID: topicID, Content: content})
			expectStatus(t, w, http.StatusCreated)
			return topicID
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			registerNotificationHandlers.Do(EventHandlers.RegisterNotificationEventHandlers)
			for _, u := range []int{f.admin, f.guestUser, f.member, f.noRole} {
				f.exec(t, "INSERT INTO user_notification_setting (user_id, notification_type, disable_push) VALUES (?, 'mention', TRUE)", u)
			}
			// admin is quoted, guest-role is @mentioned twice, the author mentions themself.
			content := fmt.Sprintf("[quote=\"admin\" user-id=%d]Hi[/quote] @guest-role , @member  and @guest-role  again", f.admin)

			topicID := tt.send(t, f, content)
			postID := f.count(t, "SELECT MAX(id) FROM posts WHERE topic_id = ?", topicID)

			got := mentionsFor(t, f, 2)
			for user, want := range map[int]int{f.admin: 1, f.guestUser: 1, f.member: 0, f.noRole: 0} {
				if len(got[user]) != want {
					t.Errorf("user %d got %d mention notifications, want %d", user, len(got[user]), want)
				}
			}
			for user, mentions := range got {
				for _, m := range mentions {
					if m.UserId != f.member || m.UserName != "member" || m.PostId != postID || m.TopicId != topicID || m.TopicName != "Tavern" {
						t.Errorf("mention to user %d = %+v, want from member in post %d of topic %d (Tavern)", user, m, postID, topicID)
					}
				}
			}
		})
	}
}

func TestMentions_PlainPostNotifiesNobody(t *testing.T) {
	f := newFixture(t)
	registerNotificationHandlers.Do(EventHandlers.RegisterNotificationEventHandlers)

	w := f.do(t, "POST", "/topic/create", f.member, Controllers.CreateTopicRequest{SubforumId: f.subA, Title: "Tavern", Content: "admin@example.com, no mentions"})
	expectStatus(t, w, http.StatusCreated)

	if got := mentionsFor(t, f, 0); len(got) != 0 {
		t.Errorf("got mention notifications %v, want none", got)
	}
}
