package test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
)

const draftGroup = "11111111-2222-3333-4444-555555555555"

func (f *fixture) addDraft(t *testing.T, userID int, draftID, content string, published bool) int {
	t.Helper()
	return f.insert(t, "INSERT INTO post_drafts (draft_id, user_id, is_manual, is_published, content) VALUES (?, ?, 0, ?, ?)",
		draftID, userID, published, content)
}

func (f *fixture) draftContent(t *testing.T, id int) string {
	t.Helper()
	var content string
	if err := f.db.QueryRow("SELECT content FROM post_drafts WHERE id = ?", id).Scan(&content); err != nil {
		t.Fatalf("loading draft %d: %v", id, err)
	}
	return content
}

func TestCreatePostDraft_Permissions(t *testing.T) {
	tests := []struct {
		name       string
		user       func(f *fixture) int
		wantStatus int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"guest role", func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"no role", func(f *fixture) int { return f.noRole }, http.StatusForbidden},
		{"member", func(f *fixture) int { return f.member }, http.StatusCreated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			w := f.do(t, "POST", "/post-draft/create", tt.user(f), map[string]any{"content": "Hello"})
			expectStatus(t, w, tt.wantStatus)
		})
	}
}

func TestUpdatePostDraft_Permissions(t *testing.T) {
	tests := []struct {
		name       string
		user       func(f *fixture) int
		wantStatus int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"guest role", func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"no role", func(f *fixture) int { return f.noRole }, http.StatusForbidden},
		{"another user's draft", func(f *fixture) int { return f.admin }, http.StatusNotFound},
		{"owner", func(f *fixture) int { return f.member }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			id := f.addDraft(t, f.member, draftGroup, "Old", false)
			w := f.do(t, "POST", fmt.Sprintf("/post-draft/update/%d", id), tt.user(f), map[string]any{"content": "New"})
			expectStatus(t, w, tt.wantStatus)

			want := "Old"
			if tt.wantStatus == http.StatusOK {
				want = "New"
			}
			if got := f.draftContent(t, id); got != want {
				t.Errorf("content = %q, want %q", got, want)
			}
		})
	}
}

func TestCreatePostDraft_PublishedGroup(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T, f *fixture)
		draftID    string
		wantStatus int
		wantRows   int
	}{
		{
			// The first autosave was still in flight when the post was created.
			name: "post created from the group before any draft row",
			setup: func(t *testing.T, f *fixture) {
				topicID := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Tavern")
				f.exec(t, "INSERT INTO posts (topic_id, author_user_id, content, from_draft_id) VALUES (?, ?, 'Sent', ?)",
					topicID, f.member, draftGroup)
			},
			draftID: draftGroup, wantStatus: http.StatusConflict, wantRows: 0,
		},
		{
			name: "group marked published before posts.from_draft_id existed",
			setup: func(t *testing.T, f *fixture) {
				f.addDraft(t, f.member, draftGroup, "Sent", true)
			},
			draftID: draftGroup, wantStatus: http.StatusConflict, wantRows: 1,
		},
		{
			name:    "unpublished group",
			setup:   func(t *testing.T, f *fixture) { f.addDraft(t, f.member, draftGroup, "Earlier", false) },
			draftID: draftGroup, wantStatus: http.StatusCreated, wantRows: 2,
		},
		{
			name:    "new group",
			setup:   func(t *testing.T, f *fixture) {},
			draftID: draftGroup, wantStatus: http.StatusCreated, wantRows: 1,
		},
		{
			name:    "draft id too long",
			setup:   func(t *testing.T, f *fixture) {},
			draftID: strings.Repeat("a", 37), wantStatus: http.StatusBadRequest, wantRows: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tt.setup(t, f)

			w := f.do(t, "POST", "/post-draft/create", f.member, map[string]any{"draft_id": tt.draftID, "content": "Late save"})
			expectStatus(t, w, tt.wantStatus)

			if got := f.count(t, "SELECT COUNT(*) FROM post_drafts WHERE draft_id = ?", tt.draftID); got != tt.wantRows {
				t.Errorf("draft rows = %d, want %d", got, tt.wantRows)
			}
		})
	}
}

func TestCreatePostDraft_WithoutDraftIDStartsNewGroup(t *testing.T) {
	f := newFixture(t)
	w := f.do(t, "POST", "/post-draft/create", f.member, map[string]any{"content": "Hello"})
	expectStatus(t, w, http.StatusCreated)

	var resp Controllers.PostDraftResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(resp.DraftID) != 36 {
		t.Errorf("draft_id = %q, want a generated UUID", resp.DraftID)
	}
}

func TestUpdatePostDraft_PublishedGroup(t *testing.T) {
	tests := []struct {
		name        string
		publish     func(t *testing.T, f *fixture)
		content     string
		wantStatus  int
		wantContent string
	}{
		{
			name: "post created from the group",
			publish: func(t *testing.T, f *fixture) {
				topicID := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Tavern")
				w := f.do(t, "POST", "/post/create", f.member, Controllers.CreatePostRequest{
					TopicID: topicID, Content: "Sent", FromDraftID: strPtr(draftGroup),
				})
				expectStatus(t, w, http.StatusCreated)
			},
			content: "Late save", wantStatus: http.StatusConflict, wantContent: "Sent",
		},
		{
			name:    "unpublished group",
			publish: func(t *testing.T, f *fixture) {},
			content: "Edited", wantStatus: http.StatusOK, wantContent: "Edited",
		},
		{
			// MariaDB reports 0 affected rows here; that must not read as published.
			name:    "unchanged content",
			publish: func(t *testing.T, f *fixture) {},
			content: "Sent", wantStatus: http.StatusOK, wantContent: "Sent",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			id := f.addDraft(t, f.member, draftGroup, "Sent", false)
			tt.publish(t, f)

			w := f.do(t, "POST", fmt.Sprintf("/post-draft/update/%d", id), f.member, map[string]any{"content": tt.content})
			expectStatus(t, w, tt.wantStatus)

			if got := f.draftContent(t, id); got != tt.wantContent {
				t.Errorf("content = %q, want %q", got, tt.wantContent)
			}
		})
	}
}

func TestCreatePost_PublishesDraftGroup(t *testing.T) {
	f := newFixture(t)
	topicID := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Tavern")
	own := f.addDraft(t, f.member, draftGroup, "Sent", false)
	// Same group id under another user: the poster must not be able to publish it.
	other := f.addDraft(t, f.admin, draftGroup, "Theirs", false)

	w := f.do(t, "POST", "/post/create", f.member, Controllers.CreatePostRequest{
		TopicID: topicID, Content: "Sent", FromDraftID: strPtr(draftGroup),
	})
	expectStatus(t, w, http.StatusCreated)

	if got := f.count(t, "SELECT COUNT(*) FROM posts WHERE topic_id = ? AND from_draft_id = ?", topicID, draftGroup); got != 1 {
		t.Errorf("posts with from_draft_id = %d, want 1", got)
	}
	if got := f.count(t, "SELECT is_published FROM post_drafts WHERE id = ?", own); got != 1 {
		t.Errorf("own draft is_published = %d, want 1", got)
	}
	if got := f.count(t, "SELECT is_published FROM post_drafts WHERE id = ?", other); got != 0 {
		t.Errorf("other user's draft is_published = %d, want 0", got)
	}
}

func TestCreatePost_InvalidDraftID(t *testing.T) {
	f := newFixture(t)
	topicID := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Tavern")

	w := f.do(t, "POST", "/post/create", f.member, Controllers.CreatePostRequest{
		TopicID: topicID, Content: "Sent", FromDraftID: strPtr(strings.Repeat("a", 37)),
	})
	expectStatus(t, w, http.StatusBadRequest)

	if got := f.count(t, "SELECT COUNT(*) FROM posts WHERE topic_id = ?", topicID); got != 0 {
		t.Errorf("posts = %d, want 0", got)
	}
}
