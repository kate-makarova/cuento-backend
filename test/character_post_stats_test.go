package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/EventHandlers"
	"database/sql"
	"testing"
)

// Deleting a character's latest post used to leave date_last_post on the deleted post.
func TestDecrementCharacterPostStats(t *testing.T) {
	tests := []struct {
		name         string
		postDates    []string // the character's episode posts, oldest first
		deleteLatest bool
		startCount   int
		wantCount    int
		wantLastPost string // "" = NULL
	}{
		{"latest post deleted falls back to the previous post", []string{"2026-11-01 10:00:00", "2026-11-20 10:00:00"}, true, 2, 1, "2026-11-01 10:00:00"},
		{"older post deleted keeps the latest date", []string{"2026-11-01 10:00:00", "2026-11-20 10:00:00"}, false, 2, 1, "2026-11-20 10:00:00"},
		{"only post deleted clears the date", []string{"2026-11-01 10:00:00"}, true, 1, 0, ""},
		{"count never goes below zero", []string{"2026-11-01 10:00:00"}, true, 0, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			characterID, _ := f.addCharacter(t, f.subA, f.member, "Hero")
			profileID := f.count(t, "SELECT id FROM character_profile_base WHERE character_id = ?", characterID)
			episode := f.addTopic(t, f.subA, f.member, Entities.EpisodeTopic, "Scene")

			var postIDs []int
			for _, date := range tt.postDates {
				postIDs = append(postIDs, f.insert(t,
					"INSERT INTO posts (topic_id, author_user_id, content, character_profile_id, date_created) VALUES (?, ?, 'x', ?, ?)",
					episode, f.member, profileID, date))
			}
			f.exec(t, "UPDATE character_base SET total_posts = ?, date_last_post = ? WHERE id = ?",
				tt.startCount, tt.postDates[len(tt.postDates)-1], characterID)

			deleted := postIDs[0]
			if tt.deleteLatest {
				deleted = postIDs[len(postIDs)-1]
			}
			f.exec(t, "UPDATE posts SET is_deleted = 1 WHERE id = ?", deleted)

			if err := EventHandlers.DecrementCharacterPostStats(f.db, int64(characterID)); err != nil {
				t.Fatalf("DecrementCharacterPostStats: %v", err)
			}

			var count int
			var lastPost sql.NullString
			if err := f.db.QueryRow("SELECT total_posts, DATE_FORMAT(date_last_post, '%Y-%m-%d %H:%i:%s') FROM character_base WHERE id = ?", characterID).
				Scan(&count, &lastPost); err != nil {
				t.Fatal(err)
			}
			if count != tt.wantCount {
				t.Errorf("total_posts = %d, want %d", count, tt.wantCount)
			}
			if lastPost.String != tt.wantLastPost {
				t.Errorf("date_last_post = %q, want %q", lastPost.String, tt.wantLastPost)
			}
		})
	}
}

func TestDecrementCharacterPostStats_DatabaseError(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "RENAME TABLE posts TO posts_unavailable")

	if err := EventHandlers.DecrementCharacterPostStats(f.db, 1); err == nil {
		t.Error("expected an error when the posts table is missing")
	}
}
