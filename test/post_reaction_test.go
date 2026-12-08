package test

import (
	"encoding/json"
	"net/http"
	"testing"

	"cuento-backend/src/Entities"
)

// reactionSetup creates a post by the admin in subA with one active reaction
// that both the member and the guest-role user have added.
func reactionSetup(t *testing.T) (f *fixture, postID, reactionID int) {
	t.Helper()
	f = newFixture(t)
	topicID := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Topic")
	postID = f.addPost(t, topicID, f.admin, "Hello")
	reactionID = f.insert(t, "INSERT INTO reactions (url, is_active) VALUES ('r.png', true)")
	f.exec(t, "INSERT INTO post_reaction (post_id, reaction_id, user_id) VALUES (?, ?, ?), (?, ?, ?)",
		postID, reactionID, f.member, postID, reactionID, f.guestUser)
	return f, postID, reactionID
}

func (f *fixture) hasReaction(t *testing.T, postID, reactionID, userID int) bool {
	t.Helper()
	return f.count(t, "SELECT COUNT(*) FROM post_reaction WHERE post_id = ? AND reaction_id = ? AND user_id = ?",
		postID, reactionID, userID) > 0
}

func TestRemovePostReaction_Permissions(t *testing.T) {
	tests := []struct {
		name       string
		user       func(f *fixture) int
		wantStatus int
	}{
		{"unauthenticated", func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"guest role", func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"no role", func(f *fixture) int { return f.noRole }, http.StatusForbidden},
		{"member", func(f *fixture) int { return f.member }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, postID, reactionID := reactionSetup(t)
			w := f.do(t, "POST", "/post-reaction/delete", tt.user(f), map[string]int{"post_id": postID, "reaction_id": reactionID})
			if w.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
		})
	}
}

func TestRemovePostReaction_RemovesOnlyOwnReaction(t *testing.T) {
	f, postID, reactionID := reactionSetup(t)

	w := f.do(t, "POST", "/post-reaction/delete", f.member, map[string]int{"post_id": postID, "reaction_id": reactionID})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var resp struct {
		Removed bool `json:"removed"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if !resp.Removed {
		t.Errorf("removed = false, want true")
	}
	if f.hasReaction(t, postID, reactionID, f.member) {
		t.Errorf("member's reaction still present")
	}
	if !f.hasReaction(t, postID, reactionID, f.guestUser) {
		t.Errorf("another user's reaction was removed")
	}
}

func TestRemovePostReaction_NotPresentIsNoOp(t *testing.T) {
	tests := []struct {
		name string
		body func(postID, reactionID int) map[string]int
	}{
		{"already removed", func(p, r int) map[string]int { return map[string]int{"post_id": p, "reaction_id": r} }},
		{"unknown post", func(p, r int) map[string]int { return map[string]int{"post_id": 999999, "reaction_id": r} }},
		{"unknown reaction", func(p, r int) map[string]int { return map[string]int{"post_id": p, "reaction_id": 999999} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, postID, reactionID := reactionSetup(t)
			f.exec(t, "DELETE FROM post_reaction WHERE user_id = ?", f.member)

			w := f.do(t, "POST", "/post-reaction/delete", f.member, tt.body(postID, reactionID))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
			}
			var resp struct {
				Removed bool `json:"removed"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decoding response: %v", err)
			}
			if resp.Removed {
				t.Errorf("removed = true, want false")
			}
			if got := f.count(t, "SELECT COUNT(*) FROM post_reaction"); got != 1 {
				t.Errorf("post_reaction rows = %d, want 1 (guest's reaction untouched)", got)
			}
		})
	}
}

func TestRemovePostReaction_InvalidBody(t *testing.T) {
	tests := []struct {
		name string
		body interface{}
	}{
		{"missing reaction_id", map[string]int{"post_id": 1}},
		{"missing post_id", map[string]int{"reaction_id": 1}},
		{"wrong type", map[string]string{"post_id": "x", "reaction_id": "y"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, _, _ := reactionSetup(t)
			w := f.do(t, "POST", "/post-reaction/delete", f.member, tt.body)
			if w.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
			}
			if got := f.count(t, "SELECT COUNT(*) FROM post_reaction"); got != 2 {
				t.Errorf("post_reaction rows = %d, want 2", got)
			}
		})
	}
}

// reactTarget creates a post by the admin in the given subforum and an active reaction.
func reactTarget(t *testing.T, f *fixture, subforumID int) (postID, reactionID int) {
	t.Helper()
	topicID := f.addTopic(t, subforumID, f.admin, Entities.GeneralTopic, "Topic")
	postID = f.addPost(t, topicID, f.admin, "Hello")
	reactionID = f.insert(t, "INSERT INTO reactions (url, is_active) VALUES ('r.png', true)")
	return postID, reactionID
}

func TestReactToPost_Permissions(t *testing.T) {
	tests := []struct {
		name       string
		subforum   func(f *fixture) int
		user       func(f *fixture) int
		setup      func(t *testing.T, f *fixture)
		wantStatus int
	}{
		{"unauthenticated", func(f *fixture) int { return f.subA }, func(f *fixture) int { return 0 }, nil, http.StatusUnauthorized},
		{"no role", func(f *fixture) int { return f.subA }, func(f *fixture) int { return f.noRole }, nil, http.StatusForbidden},
		{"subforum permission but guest role", func(f *fixture) int { return f.subA }, func(f *fixture) int { return f.guestUser }, nil, http.StatusForbidden},
		{"member role but no permission for this subforum", func(f *fixture) int { return f.subB }, func(f *fixture) int { return f.member }, nil, http.StatusForbidden},
		{"member role and subforum permission", func(f *fixture) int { return f.subA }, func(f *fixture) int { return f.member }, nil, http.StatusCreated},
		{"private subforum, not on the access list", func(f *fixture) int { return f.subPrivate }, func(f *fixture) int { return f.member }, nil, http.StatusForbidden},
		{"private subforum, on the access list", func(f *fixture) int { return f.subPrivate }, func(f *fixture) int { return f.member }, func(t *testing.T, f *fixture) {
			f.exec(t, "INSERT INTO private_subforum_users (subforum_id, user_id) VALUES (?, ?)", f.subPrivate, f.member)
		}, http.StatusCreated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			postID, reactionID := reactTarget(t, f, tt.subforum(f))
			if tt.setup != nil {
				tt.setup(t, f)
			}
			userID := tt.user(f)

			w := f.do(t, "POST", "/post-reaction/create", userID, map[string]int{"post_id": postID, "reaction_id": reactionID})
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
			saved := userID != 0 && f.hasReaction(t, postID, reactionID, userID)
			if want := tt.wantStatus == http.StatusCreated; saved != want {
				t.Errorf("reaction saved = %v, want %v", saved, want)
			}
		})
	}
}

func TestReactToPost_Rejected(t *testing.T) {
	tests := []struct {
		name       string
		body       func(t *testing.T, f *fixture, postID, reactionID int) interface{}
		setup      func(t *testing.T, f *fixture, postID, reactionID int)
		wantStatus int
		wantRows   int
	}{
		{"own post", func(t *testing.T, f *fixture, p, r int) interface{} {
			topicID := f.addTopic(t, f.subA, f.member, Entities.GeneralTopic, "Mine")
			return map[string]int{"post_id": f.addPost(t, topicID, f.member, "Mine"), "reaction_id": r}
		}, nil, http.StatusBadRequest, 0},
		{"same reaction twice", func(t *testing.T, f *fixture, p, r int) interface{} {
			return map[string]int{"post_id": p, "reaction_id": r}
		}, func(t *testing.T, f *fixture, p, r int) {
			f.exec(t, "INSERT INTO post_reaction (post_id, reaction_id, user_id) VALUES (?, ?, ?)", p, r, f.member)
		}, http.StatusConflict, 1},
		{"unknown post", func(t *testing.T, f *fixture, p, r int) interface{} {
			return map[string]int{"post_id": 999999, "reaction_id": r}
		}, nil, http.StatusNotFound, 0},
		{"missing reaction_id", func(t *testing.T, f *fixture, p, r int) interface{} {
			return map[string]int{"post_id": p}
		}, nil, http.StatusBadRequest, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			postID, reactionID := reactTarget(t, f, f.subA)
			if tt.setup != nil {
				tt.setup(t, f, postID, reactionID)
			}

			w := f.do(t, "POST", "/post-reaction/create", f.member, tt.body(t, f, postID, reactionID))
			if w.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
			if got := f.count(t, "SELECT COUNT(*) FROM post_reaction"); got != tt.wantRows {
				t.Errorf("post_reaction rows = %d, want %d", got, tt.wantRows)
			}
		})
	}
}
