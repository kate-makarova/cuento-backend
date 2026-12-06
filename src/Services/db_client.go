package Services

import (
	"database/sql"
	"errors"
	"os"
	"time"

	"cuento-backend/config"
	"cuento-backend/src/Logging"

	_ "github.com/go-sql-driver/mysql"
)

// OpenDB connects to the database described by cfg.
func OpenDB(cfg *config.DBConfig) *sql.DB {
	dsn := cfg.DSN()

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		Logging.Errorf("", "Error opening database: %v", err)
		os.Exit(1)
	}

	// Retry connection for Docker startup timing
	for i := 0; i < 10; i++ {
		err = db.Ping()
		if err == nil {
			break
		}
		Logging.Warnf("", "Database not ready, retrying... (%d/10)", i+1)
		time.Sleep(2 * time.Second)
	}

	if err != nil {
		Logging.Errorf("", "Could not connect to database: %v", err)
		os.Exit(1)
	}

	Logging.Infof("", "Successfully connected to the database")
	return db
}

// LogDBError logs err from a query or statement whose failure the caller can live with. A
// missing row (sql.ErrNoRows) is not logged. The entry points at the caller's line.
func LogDBError(db *sql.DB, action string, err error) {
	if err == nil || errors.Is(err, sql.ErrNoRows) {
		return
	}
	Logging.ErrorfDepth(1, InstanceOf(db), "%s: %v", action, err)
}
