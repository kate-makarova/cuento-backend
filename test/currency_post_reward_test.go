package test

import (
	"cuento-backend/src/EventHandlers"
	"fmt"
	"testing"
)

const gamePostReward = "currency_income_game_post"

func (f *fixture) setBalance(t *testing.T, userID, amount int) {
	t.Helper()
	f.exec(t, "INSERT INTO currency_user_account (user_id, amount) VALUES (?, ?)", userID, amount)
}

func (f *fixture) addCurrencyTransaction(t *testing.T, userID, txType, amount int, key, metadata string) {
	t.Helper()
	f.exec(t, `INSERT INTO currency_user_transactions (user_id, type, amount, datetime, status, income_type_key, metadata)
		VALUES (?, ?, ?, NOW(), 1, ?, ?)`, userID, txType, amount, key, metadata)
}

func (f *fixture) balance(t *testing.T, userID int) int {
	t.Helper()
	return f.count(t, "SELECT amount FROM currency_user_account WHERE user_id = ?", userID)
}

func TestReverseGamePostReward_TakesBackTheReward(t *testing.T) {
	tests := []struct {
		name          string
		balance       int
		reward        int
		currentReward int // game post reward configured now
		wantBalance   int
	}{
		{"rewarded post", 10, 3, 3, 7},
		{"reward amount changed since the post", 10, 3, 50, 7},
		{"balance below the reward goes negative", 1, 3, 3, -2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.exec(t, "UPDATE currency_income_types SET amount = ?, is_active = 1 WHERE `key` = ?", tt.currentReward, gamePostReward)
			f.setBalance(t, f.member, tt.balance)
			f.addCurrencyTransaction(t, f.member, 1, tt.reward, gamePostReward, `{"topic_id": 5, "post_id": 42}`)
			f.addCurrencyTransaction(t, f.member, 1, 9, gamePostReward, `{"topic_id": 5, "post_id": 420}`)

			reversal, err := EventHandlers.ReverseGamePostReward(f.db, 42)
			if err != nil {
				t.Fatalf("ReverseGamePostReward: %v", err)
			}

			if reversal == nil {
				t.Fatal("got no reversal, want one")
			}
			if reversal.UserID != f.member || reversal.Amount != tt.reward || reversal.TopicID != 5 || reversal.TotalAmount != tt.wantBalance {
				t.Errorf("reversal = %+v, want user %d, amount %d, topic 5, total %d", *reversal, f.member, tt.reward, tt.wantBalance)
			}
			if got := f.balance(t, f.member); got != tt.wantBalance {
				t.Errorf("balance = %d, want %d", got, tt.wantBalance)
			}
			if got := f.count(t, `SELECT COUNT(*) FROM currency_user_transactions
				WHERE user_id = ? AND type = -1 AND amount = ? AND status = 1 AND income_type_key = ?
				  AND JSON_VALUE(metadata, '$.post_id') = 42 AND JSON_VALUE(metadata, '$.topic_id') = 5`,
				f.member, tt.reward, EventHandlers.CurrencySpendPostDelete); got != 1 {
				t.Errorf("post_delete spend transactions = %d, want 1", got)
			}
			if got := f.count(t, "SELECT COUNT(*) FROM currency_user_transactions"); got != 3 {
				t.Errorf("transactions in total = %d, want 3 (rewards kept, one spend added)", got)
			}
		})
	}
}

func TestReverseGamePostReward_NoReward(t *testing.T) {
	tests := []struct {
		name     string
		metadata string
		key      string
	}{
		{"post earned nothing", "", ""},
		{"reward belongs to another post", `{"topic_id": 5, "post_id": 420}`, gamePostReward},
		{"milestone reward is not a post reward", `{"post_count": 42}`, "currency_income_100_game_posts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.setBalance(t, f.member, 10)
			if tt.key != "" {
				f.addCurrencyTransaction(t, f.member, 1, 3, tt.key, tt.metadata)
			}

			reversal, err := EventHandlers.ReverseGamePostReward(f.db, 42)
			if err != nil {
				t.Fatalf("ReverseGamePostReward: %v", err)
			}
			if reversal != nil {
				t.Errorf("reversal = %+v, want none", *reversal)
			}
			if got := f.balance(t, f.member); got != 10 {
				t.Errorf("balance = %d, want 10", got)
			}
			if got := f.count(t, "SELECT COUNT(*) FROM currency_user_transactions WHERE income_type_key = ?", EventHandlers.CurrencySpendPostDelete); got != 0 {
				t.Errorf("post_delete spend transactions = %d, want 0", got)
			}
		})
	}
}

func TestReverseGamePostReward_OnlyOnce(t *testing.T) {
	f := newFixture(t)
	f.setBalance(t, f.member, 10)
	f.addCurrencyTransaction(t, f.member, 1, 3, gamePostReward, `{"topic_id": 5, "post_id": 42}`)

	for i := 0; i < 2; i++ {
		if _, err := EventHandlers.ReverseGamePostReward(f.db, 42); err != nil {
			t.Fatalf("ReverseGamePostReward call %d: %v", i+1, err)
		}
	}

	if got := f.balance(t, f.member); got != 7 {
		t.Errorf("balance = %d, want 7", got)
	}
	if got := f.count(t, "SELECT COUNT(*) FROM currency_user_transactions WHERE income_type_key = ?", EventHandlers.CurrencySpendPostDelete); got != 1 {
		t.Errorf("post_delete spend transactions = %d, want 1", got)
	}
}

func TestReverseGamePostReward_DatabaseError(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "RENAME TABLE currency_user_transactions TO currency_user_transactions_unavailable")

	if _, err := EventHandlers.ReverseGamePostReward(f.db, 42); err == nil {
		t.Error("expected an error when the transactions table is missing")
	}
}

func TestMilestoneAlreadyPaid(t *testing.T) {
	gameKeys := []string{"currency_income_1000_game_posts", "currency_income_500_game_posts", "currency_income_100_game_posts"}
	tests := []struct {
		name      string
		paidKey   string
		paidCount int
		otherUser bool
		postCount int
		want      bool
	}{
		{"same milestone at the same count", "currency_income_100_game_posts", 100, false, 100, true},
		{"larger milestone at the same count", "currency_income_500_game_posts", 500, false, 500, true},
		{"same milestone at a later count", "currency_income_100_game_posts", 100, false, 200, false},
		{"general post milestone at the same count", "currency_income_100_general_posts", 100, false, 100, false},
		{"another user's milestone", "currency_income_100_game_posts", 100, true, 100, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			owner := f.member
			if tt.otherUser {
				owner = f.admin
			}
			f.addCurrencyTransaction(t, owner, 1, 5, tt.paidKey, fmt.Sprintf(`{"post_count": %d}`, tt.paidCount))

			paid, err := EventHandlers.MilestoneAlreadyPaid(f.db, f.member, gameKeys, tt.postCount)
			if err != nil {
				t.Fatalf("MilestoneAlreadyPaid: %v", err)
			}
			if paid != tt.want {
				t.Errorf("MilestoneAlreadyPaid = %v, want %v", paid, tt.want)
			}
		})
	}
}
