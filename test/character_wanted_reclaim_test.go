package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// reclaimSetup is one wanted listing ("Baron") that three characters claimed in turn;
// all three went inactive, so the listing is free again.
type reclaimSetup struct {
	f             *fixture
	wantedID      int
	wantedTopicID int
	claimID       int
	chars         [3]int
	records       [3]int
}

func newReclaimSetup(t *testing.T) *reclaimSetup {
	t.Helper()
	f := newFixture(t)
	s := &reclaimSetup{f: f}
	s.wantedTopicID = f.addTopic(t, f.subA, f.admin, Entities.WantedCharacterTopic, "Baron")
	s.claimID = f.insert(t, "INSERT INTO character_claim (name, is_claimed) VALUES ('Baron', false)")
	s.wantedID = f.insert(t, "INSERT INTO wanted_character_base (name, is_claimed, author_user_id, character_claim_id, topic_id) VALUES ('Baron', false, ?, ?, ?)",
		f.admin, s.claimID, s.wantedTopicID)
	for i := range s.chars {
		s.chars[i], _ = f.addCharacter(t, f.subA, f.member, fmt.Sprintf("Baron %d", i+1))
		f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.InactiveCharacter, s.chars[i])
		s.records[i] = f.insert(t, `INSERT INTO claim_record (claim_id, user_id, is_guest, claim_date, claim_expiration_date, character_id, claim_created_with_character_sheet)
			VALUES (?, ?, false, NOW() - INTERVAL ? DAY, NOW() - INTERVAL ? DAY, ?, true)`, s.claimID, f.member, 30-i*10, 30-i*10, s.chars[i])
	}
	f.exec(t, "UPDATE character_claim SET claim_record_id = ? WHERE id = ?", s.records[2], s.claimID)
	return s
}

func (s *reclaimSetup) addBooking(t *testing.T, expiresInDays int) {
	t.Helper()
	s.f.exec(t, "INSERT INTO claim_record (claim_id, user_id, is_guest, claim_date, claim_expiration_date) VALUES (?, ?, false, NOW(), NOW() + INTERVAL ? DAY)",
		s.claimID, s.f.admin, expiresInDays)
}

func (s *reclaimSetup) wantedClaimed(t *testing.T) bool {
	t.Helper()
	return s.f.count(t, "SELECT is_claimed FROM wanted_character_base WHERE id = ?", s.wantedID) == 1
}

func TestFindWantedClaimLink_Availability(t *testing.T) {
	tests := []struct {
		name          string
		prepare       func(t *testing.T, s *reclaimSetup)
		wantHeld      bool
		wantAvailable bool
	}{
		{"free after all claimants went inactive", func(t *testing.T, s *reclaimSetup) {}, false, true},
		{"listing deactivated", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE wanted_character_base SET wanted_character_status = 1 WHERE id = ?", s.wantedID)
		}, false, false},
		{"listing deleted", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE wanted_character_base SET is_deleted = true WHERE id = ?", s.wantedID)
		}, false, false},
		{"listing topic deleted", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, s.wantedTopicID)
		}, false, false},
		{"someone else booked it", func(t *testing.T, s *reclaimSetup) { s.addBooking(t, 3) }, false, false},
		{"someone else's booking expired", func(t *testing.T, s *reclaimSetup) { s.addBooking(t, -1) }, false, true},
		{"another character claimed it", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE wanted_character_base SET is_claimed = true WHERE id = ?", s.wantedID)
		}, false, false},
		{"still held by this character", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE wanted_character_base SET is_claimed = true WHERE id = ?", s.wantedID)
			s.f.exec(t, "UPDATE character_claim SET claim_record_id = ? WHERE id = ?", s.records[1], s.claimID)
		}, true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newReclaimSetup(t)
			tt.prepare(t, s)

			link, err := Services.FindWantedClaimLink(s.f.db, s.chars[1])
			if err != nil {
				t.Fatalf("FindWantedClaimLink: %v", err)
			}
			if link == nil {
				t.Fatal("expected a link, got nil")
			}
			if link.WantedCharacterID != s.wantedID || link.ClaimRecordID != s.records[1] || link.ClaimID != s.claimID {
				t.Errorf("link points at wanted %d record %d claim %d, want wanted %d record %d claim %d",
					link.WantedCharacterID, link.ClaimRecordID, link.ClaimID, s.wantedID, s.records[1], s.claimID)
			}
			if link.Held != tt.wantHeld || link.Available != tt.wantAvailable {
				t.Errorf("held=%v available=%v, want held=%v available=%v", link.Held, link.Available, tt.wantHeld, tt.wantAvailable)
			}
		})
	}
}

func TestFindWantedClaimLink_NoWantedClaim(t *testing.T) {
	s := newReclaimSetup(t)
	charID, _ := s.f.addCharacter(t, s.f.subA, s.f.member, "Free spirit")

	link, err := Services.FindWantedClaimLink(s.f.db, charID)
	if err != nil {
		t.Fatalf("FindWantedClaimLink: %v", err)
	}
	if link != nil {
		t.Errorf("expected nil link, got %+v", link)
	}
	if link.Reclaimable() {
		t.Error("nil link must not be reclaimable")
	}
}

func TestGetCharacterWantedReclaim(t *testing.T) {
	tests := []struct {
		name     string
		prepare  func(t *testing.T, s *reclaimSetup)
		wantName string
	}{
		{"free listing is offered", func(t *testing.T, s *reclaimSetup) {}, "Baron"},
		{"booked listing is not offered", func(t *testing.T, s *reclaimSetup) { s.addBooking(t, 3) }, ""},
		{"inactive listing is not offered", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE wanted_character_base SET wanted_character_status = 1 WHERE id = ?", s.wantedID)
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newReclaimSetup(t)
			tt.prepare(t, s)

			w := s.f.do(t, "GET", fmt.Sprintf("/character/%d/wanted-reclaim", s.chars[0]), s.f.admin, nil)
			expectStatus(t, w, http.StatusOK)
			var body struct {
				WantedCharacter *struct {
					Id   int    `json:"id"`
					Name string `json:"name"`
				} `json:"wanted_character"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("decoding response: %v", err)
			}
			got := ""
			if body.WantedCharacter != nil {
				got = body.WantedCharacter.Name
				if body.WantedCharacter.Id != s.wantedID {
					t.Errorf("wanted id = %d, want %d", body.WantedCharacter.Id, s.wantedID)
				}
			}
			if got != tt.wantName {
				t.Errorf("offered %q, want %q", got, tt.wantName)
			}
		})
	}
}

func TestActivateCharacter_WantedReclaim(t *testing.T) {
	tests := []struct {
		name        string
		prepare     func(t *testing.T, s *reclaimSetup)
		body        interface{}
		wantStatus  int
		wantClaimed bool
	}{
		{"no body leaves the listing free", func(t *testing.T, s *reclaimSetup) {}, nil, http.StatusOK, false},
		{"declining the re-claim leaves the listing free", func(t *testing.T, s *reclaimSetup) {}, map[string]bool{"reclaim_wanted": false}, http.StatusOK, false},
		{"re-claim of a free listing", func(t *testing.T, s *reclaimSetup) {}, map[string]bool{"reclaim_wanted": true}, http.StatusOK, true},
		{"re-claim of a booked listing", func(t *testing.T, s *reclaimSetup) { s.addBooking(t, 3) }, map[string]bool{"reclaim_wanted": true}, http.StatusConflict, false},
		{"re-claim of an inactive listing", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE wanted_character_base SET wanted_character_status = 1 WHERE id = ?", s.wantedID)
		}, map[string]bool{"reclaim_wanted": true}, http.StatusConflict, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newReclaimSetup(t)
			tt.prepare(t, s)

			w := s.f.do(t, "POST", fmt.Sprintf("/character/activate/%d", s.chars[1]), s.f.admin, tt.body)
			expectStatus(t, w, tt.wantStatus)

			if got := s.wantedClaimed(t); got != tt.wantClaimed {
				t.Errorf("wanted is_claimed = %v, want %v", got, tt.wantClaimed)
			}
			wantCharStatus := Entities.ActiveCharacter
			if tt.wantStatus != http.StatusOK {
				wantCharStatus = Entities.InactiveCharacter
			}
			if got := s.f.count(t, "SELECT character_status FROM character_base WHERE id = ?", s.chars[1]); got != int(wantCharStatus) {
				t.Errorf("character_status = %d, want %d", got, wantCharStatus)
			}
			if tt.wantClaimed {
				if got := s.f.count(t, "SELECT claim_record_id FROM character_claim WHERE id = ? AND is_claimed = true", s.claimID); got != s.records[1] {
					t.Errorf("claim held by record %d, want %d", got, s.records[1])
				}
			}
		})
	}
}

func TestActivateCharacter_ReclaimWithoutWantedLink(t *testing.T) {
	f := newFixture(t)
	charID, _ := f.addCharacter(t, f.subA, f.member, "Free spirit")
	f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.InactiveCharacter, charID)

	w := f.do(t, "POST", fmt.Sprintf("/character/activate/%d", charID), f.admin, map[string]bool{"reclaim_wanted": true})
	expectStatus(t, w, http.StatusConflict)
}

func TestAcceptCharacter_WantedClaim(t *testing.T) {
	tests := []struct {
		name        string
		prepare     func(t *testing.T, s *reclaimSetup)
		body        interface{}
		wantStatus  int
		wantClaimed bool
	}{
		{"new character keeps the claim it holds", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE wanted_character_base SET is_claimed = true WHERE id = ?", s.wantedID)
			s.f.exec(t, "UPDATE character_claim SET claim_record_id = ? WHERE id = ?", s.records[1], s.claimID)
		}, map[string]bool{}, http.StatusOK, true},
		{"returning character does not take the listing silently", func(t *testing.T, s *reclaimSetup) {}, map[string]bool{}, http.StatusOK, false},
		{"returning character re-claims a free listing", func(t *testing.T, s *reclaimSetup) {}, map[string]bool{"reclaim_wanted": true}, http.StatusOK, true},
		{"returning character cannot re-claim a listing someone else holds", func(t *testing.T, s *reclaimSetup) {
			s.f.exec(t, "UPDATE wanted_character_base SET is_claimed = true WHERE id = ?", s.wantedID)
		}, map[string]bool{"reclaim_wanted": true}, http.StatusConflict, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newReclaimSetup(t)
			s.f.exec(t, "UPDATE character_base SET character_status = ? WHERE id = ?", Entities.PendingCharacter, s.chars[1])
			tt.prepare(t, s)

			w := s.f.do(t, "POST", fmt.Sprintf("/character/accept/%d", s.chars[1]), s.f.admin, tt.body)
			expectStatus(t, w, tt.wantStatus)

			if got := s.wantedClaimed(t); got != tt.wantClaimed {
				t.Errorf("wanted is_claimed = %v, want %v", got, tt.wantClaimed)
			}
			heldByChar := s.f.count(t, "SELECT COUNT(*) FROM character_claim WHERE id = ? AND is_claimed = true AND claim_record_id = ?", s.claimID, s.records[1]) == 1
			wantHeld := tt.wantStatus == http.StatusOK && tt.wantClaimed
			if heldByChar != wantHeld {
				t.Errorf("claim slot held by this character = %v, want %v", heldByChar, wantHeld)
			}
		})
	}
}

func TestWantedReclaimEndpoints_Access(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   interface{}
		user   func(f *fixture) int
		want   int
	}{
		{"reclaim info unauthenticated", "GET", "/character/%d/wanted-reclaim", nil, func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"reclaim info guest role", "GET", "/character/%d/wanted-reclaim", nil, func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"reclaim info member", "GET", "/character/%d/wanted-reclaim", nil, func(f *fixture) int { return f.member }, http.StatusOK},
		{"activate with re-claim unauthenticated", "POST", "/character/activate/%d", map[string]bool{"reclaim_wanted": true}, func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"activate with re-claim guest role", "POST", "/character/activate/%d", map[string]bool{"reclaim_wanted": true}, func(f *fixture) int { return f.guestUser }, http.StatusForbidden},
		{"activate with re-claim member", "POST", "/character/activate/%d", map[string]bool{"reclaim_wanted": true}, func(f *fixture) int { return f.member }, http.StatusOK},
		{"accept with re-claim unauthenticated", "POST", "/character/accept/%d", map[string]bool{"reclaim_wanted": true}, func(f *fixture) int { return 0 }, http.StatusUnauthorized},
		{"accept with re-claim member", "POST", "/character/accept/%d", map[string]bool{"reclaim_wanted": true}, func(f *fixture) int { return f.member }, http.StatusForbidden},
		{"accept with re-claim admin", "POST", "/character/accept/%d", map[string]bool{"reclaim_wanted": true}, func(f *fixture) int { return f.admin }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newReclaimSetup(t)
			w := s.f.do(t, tt.method, fmt.Sprintf(tt.path, s.chars[1]), tt.user(s.f), tt.body)
			expectStatus(t, w, tt.want)

			wantClaimed := tt.method == "POST" && tt.want == http.StatusOK
			if got := s.wantedClaimed(t); got != wantClaimed {
				t.Errorf("wanted is_claimed = %v, want %v", got, wantClaimed)
			}
		})
	}
}
