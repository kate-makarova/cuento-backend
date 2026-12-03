package test

import (
	"cuento-backend/src/Services"
	"testing"
)

func TestUserActivityStorage(t *testing.T) {
	s := Services.NewUserActivityStorage()

	t.Run("Add and Remove User", func(t *testing.T) {
		s.AddUser(1, "user1")
		// Connected users stay hidden until they report a page.
		s.UpdateUserLocation(nil, 1, "forum", "1")
		active := s.GetActiveUsers()
		found := false
		for _, u := range active {
			if u.UserID == 1 && u.Username == "user1" {
				found = true
				break
			}
		}
		if !found {
			t.Error("User1 not found in active users after AddUser")
		}

		s.RemoveUser(1)
		active = s.GetActiveUsers()
		for _, u := range active {
			if u.UserID == 1 {
				t.Error("User1 still found in active users after RemoveUser")
			}
		}
	})

	t.Run("Update User Location and Get Users On Page", func(t *testing.T) {
		s.AddUser(2, "user2")
		s.AddUser(3, "user3")

		s.UpdateUserLocation(nil, 2, "topic", "10")
		s.UpdateUserLocation(nil, 3, "topic", "10")

		users := s.GetUsersOnPage("topic", "10")
		if len(users) != 2 {
			t.Errorf("Expected 2 users on topic 10, got %d", len(users))
		}

		s.UpdateUserLocation(nil, 2, "forum", "1")
		users = s.GetUsersOnPage("topic", "10")
		if len(users) != 1 {
			t.Errorf("Expected 1 user on topic 10 after user2 moved, got %d", len(users))
		}

		s.RemoveUser(2)
		s.RemoveUser(3)
	})
}
