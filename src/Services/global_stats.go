package Services

import (
	"cuento-backend/config"
	"cuento-backend/src/Entities"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
)

// GlobalStatChange is one recounted forum total, before and after the recount.
type GlobalStatChange struct {
	Name string `json:"name"`
	Old  int64  `json:"old"`
	New  int64  `json:"new"`
}

// globalStatCounts are the forum totals kept in global_stats and how each is
// counted from the data. Event handlers keep them up to date incrementally;
// RecountGlobalStats resets them to these counts.
var globalStatCounts = []struct {
	name  string
	query string
	args  []interface{}
}{
	{"total_user_number", "SELECT COUNT(*) FROM users WHERE id > 1 AND user_status = ?", []interface{}{Entities.ActiveUser}},
	{"total_character_number", "SELECT COUNT(*) FROM character_base c LEFT JOIN topics t ON t.id = c.topic_id WHERE COALESCE(t.status, -1) != ?", []interface{}{Entities.DeletedTopic}},
	{"total_active_character_number", "SELECT COUNT(*) FROM character_base c LEFT JOIN topics t ON t.id = c.topic_id WHERE COALESCE(t.status, -1) != ? AND c.character_status = ?", []interface{}{Entities.DeletedTopic, Entities.ActiveCharacter}},
	{"total_episode_number", "SELECT COUNT(*) FROM episode_base e JOIN topics t ON t.id = e.topic_id WHERE t.status != ?", []interface{}{Entities.DeletedTopic}},
	{"total_topic_number", "SELECT COUNT(*) FROM topics WHERE status != ?", []interface{}{Entities.DeletedTopic}},
	{"total_post_number", "SELECT COUNT(*) FROM posts p JOIN topics t ON t.id = p.topic_id WHERE COALESCE(p.is_deleted, 0) != 1 AND t.status != ?", []interface{}{Entities.DeletedTopic}},
	{"total_episode_post_number", "SELECT COUNT(*) FROM posts p JOIN topics t ON t.id = p.topic_id WHERE COALESCE(p.is_deleted, 0) != 1 AND t.status != ? AND t.type = ?", []interface{}{Entities.DeletedTopic, Entities.EpisodeTopic}},
}

// RecountGlobalStats recomputes every forum total and the newest user from the
// data in one transaction and returns each total's old and new value.
func RecountGlobalStats(db *sql.DB) ([]GlobalStatChange, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("starting recount transaction: %w", err)
	}
	defer tx.Rollback()

	changes := make([]GlobalStatChange, 0, len(globalStatCounts)+1)
	for _, stat := range globalStatCounts {
		change := GlobalStatChange{Name: stat.name}
		if change.Old, err = lockedStatValue(tx, stat.name); err != nil {
			return nil, err
		}
		if err := tx.QueryRow(stat.query, stat.args...).Scan(&change.New); err != nil {
			return nil, fmt.Errorf("counting %s: %w", stat.name, err)
		}
		if err := saveStat(tx, stat.name, change.New, nil); err != nil {
			return nil, err
		}
		changes = append(changes, change)
	}

	lastUser, err := recountLastUser(tx)
	if err != nil {
		return nil, err
	}
	changes = append(changes, lastUser)

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing recount: %w", err)
	}
	return changes, nil
}

// recountLastUser points last_user at the newest active user (id 0 and an empty name when there is none).
func recountLastUser(tx *sql.Tx) (GlobalStatChange, error) {
	change := GlobalStatChange{Name: "last_user"}
	var err error
	if change.Old, err = lockedStatValue(tx, "last_user"); err != nil {
		return change, err
	}
	var username string
	err = tx.QueryRow("SELECT id, username FROM users WHERE id > 1 AND user_status = ? ORDER BY id DESC LIMIT 1", Entities.ActiveUser).Scan(&change.New, &username)
	if err != nil && err != sql.ErrNoRows {
		return change, fmt.Errorf("finding the newest user: %w", err)
	}
	return change, saveStat(tx, "last_user", change.New, &username)
}

// lockedStatValue reads a total and locks its row; a missing row counts as 0.
func lockedStatValue(tx *sql.Tx, name string) (int64, error) {
	var value sql.NullInt64
	err := tx.QueryRow("SELECT stat_value FROM global_stats WHERE stat_name = ? FOR UPDATE", name).Scan(&value)
	if err != nil && err != sql.ErrNoRows {
		return 0, fmt.Errorf("reading %s: %w", name, err)
	}
	return value.Int64, nil
}

// saveStat writes a total, creating its row if it is missing. secondary is only set when given.
func saveStat(tx *sql.Tx, name string, value int64, secondary *string) error {
	var err error
	if secondary == nil {
		_, err = tx.Exec("INSERT INTO global_stats (stat_name, stat_value) VALUES (?, ?) ON DUPLICATE KEY UPDATE stat_value = VALUES(stat_value)", name, value)
	} else {
		_, err = tx.Exec("INSERT INTO global_stats (stat_name, stat_value, stat_secondary) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE stat_value = VALUES(stat_value), stat_secondary = VALUES(stat_secondary)", name, value, *secondary)
	}
	if err != nil {
		return fmt.Errorf("saving %s: %w", name, err)
	}
	return nil
}

// RecountTotalsCommand runs the recount against the database in cfg and writes
// {"totals": [...]} as one JSON line to out. Used by `cuento-backend recount-totals`,
// which the CLI runs over SSH and parses.
func RecountTotalsCommand(cfg *config.DBConfig, out io.Writer) error {
	db, err := sql.Open("mysql", cfg.DSN())
	if err != nil {
		return fmt.Errorf("opening database %s: %w", cfg.Name, err)
	}
	defer db.Close()
	if err := db.Ping(); err != nil {
		return fmt.Errorf("connecting to database %s: %w", cfg.Name, err)
	}
	changes, err := RecountGlobalStats(db)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string][]GlobalStatChange{"totals": changes})
}
