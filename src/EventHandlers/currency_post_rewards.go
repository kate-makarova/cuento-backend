package EventHandlers

import (
	"cuento-backend/src/Features"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// CurrencySpendPostDelete is a system spend key (not configurable in currency_spend_types):
// it takes back the game post reward when the post is deleted.
const CurrencySpendPostDelete = "currency_spend_post_delete"

type postMilestone struct {
	threshold int
	key       string
}

type postMilestones []postMilestone

func (m postMilestones) keys() []string {
	keys := make([]string, len(m))
	for i, milestone := range m {
		keys[i] = milestone.key
	}
	return keys
}

// recordCurrencyTransaction changes the user's balance (up for income, down for spend) and writes
// the approved transaction row, inside the caller's transaction.
func recordCurrencyTransaction(tx *sql.Tx, userID int, txType Features.CurrencyTransactionType, amount int, key string, metadata interface{}) error {
	change := amount * int(txType)
	if _, err := tx.Exec(
		"INSERT INTO currency_user_account (user_id, amount) VALUES (?, ?) ON DUPLICATE KEY UPDATE amount = amount + ?",
		userID, change, change,
	); err != nil {
		return fmt.Errorf("updating currency account of user %d: %w", userID, err)
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("encoding transaction metadata: %w", err)
	}
	if _, err := tx.Exec(
		"INSERT INTO currency_user_transactions (user_id, type, amount, datetime, status, income_type_key, metadata) VALUES (?, ?, ?, NOW(), ?, ?, ?)",
		userID, txType, amount, Features.CurrencyTransactionApproved, key, metadataJSON,
	); err != nil {
		return fmt.Errorf("writing %s transaction for user %d: %w", key, userID, err)
	}
	return nil
}

// MilestoneAlreadyPaid reports whether one of the given milestone rewards was already paid to the
// user at exactly this post count (deleting a post and posting again reaches the same count twice).
func MilestoneAlreadyPaid(db *sql.DB, userID int, keys []string, postCount int) (bool, error) {
	args := []interface{}{userID}
	for _, key := range keys {
		args = append(args, key)
	}
	args = append(args, postCount)
	var paid int
	err := db.QueryRow(`
		SELECT COUNT(*) FROM currency_user_transactions
		WHERE user_id = ?
		  AND income_type_key IN (?`+strings.Repeat(", ?", len(keys)-1)+`)
		  AND JSON_VALUE(metadata, '$.post_count') = ?`, args...).Scan(&paid)
	if err != nil {
		return false, fmt.Errorf("checking paid milestones of user %d at %d posts: %w", userID, postCount, err)
	}
	return paid > 0, nil
}

// RewardReversal describes a game post reward taken back by ReverseGamePostReward.
type RewardReversal struct {
	UserID      int
	TopicID     int
	Amount      int
	TotalAmount int
}

// ReverseGamePostReward takes back the game post reward a deleted post earned by recording a
// currency_spend_post_delete transaction for the amount originally paid. The balance may go
// negative. It returns nil when the post earned no reward or the reward was already taken back.
func ReverseGamePostReward(db *sql.DB, postID int) (*RewardReversal, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()

	// Locking the reward row makes concurrent deletes of the same post wait for each other.
	var r RewardReversal
	err = tx.QueryRow(`
		SELECT user_id, amount, COALESCE(JSON_VALUE(metadata, '$.topic_id'), 0)
		FROM currency_user_transactions
		WHERE income_type_key = 'currency_income_game_post'
		  AND type = ?
		  AND JSON_VALUE(metadata, '$.post_id') = ?
		ORDER BY id LIMIT 1
		FOR UPDATE`, Features.CurrencyTransactionIncome, postID).Scan(&r.UserID, &r.Amount, &r.TopicID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("finding the reward of post %d: %w", postID, err)
	}

	var reversed int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM currency_user_transactions
		WHERE income_type_key = ? AND JSON_VALUE(metadata, '$.post_id') = ?`,
		CurrencySpendPostDelete, postID).Scan(&reversed); err != nil {
		return nil, fmt.Errorf("checking earlier reversal of post %d: %w", postID, err)
	}
	if reversed > 0 {
		return nil, nil
	}

	if err := recordCurrencyTransaction(tx, r.UserID, Features.CurrencyTransactionSpend, r.Amount, CurrencySpendPostDelete,
		map[string]int{"topic_id": r.TopicID, "post_id": postID}); err != nil {
		return nil, err
	}
	if err := tx.QueryRow("SELECT amount FROM currency_user_account WHERE user_id = ?", r.UserID).Scan(&r.TotalAmount); err != nil {
		return nil, fmt.Errorf("reading balance of user %d: %w", r.UserID, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing reversal of post %d: %w", postID, err)
	}
	return &r, nil
}
