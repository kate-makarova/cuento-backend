package Services

import (
	"database/sql"
	"log"
	"time"

	"cuento-backend/config"

	_ "github.com/go-sql-driver/mysql"
)

// OpenDB connects to the database configured by the DB_* environment variables.
func OpenDB() *sql.DB {
	cfg := config.LoadDBConfig()
	dsn := cfg.DSN()

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("Error opening database: %v", err)
	}

	// Retry connection for Docker startup timing
	for i := 0; i < 10; i++ {
		err = db.Ping()
		if err == nil {
			break
		}
		log.Printf("Database not ready, retrying... (%d/10)", i+1)
		time.Sleep(2 * time.Second)
	}

	if err != nil {
		log.Fatalf("Could not connect to database: %v", err)
	}

	log.Println("Successfully connected to the database")
	return db
}
