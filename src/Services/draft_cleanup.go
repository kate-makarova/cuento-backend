package Services

import (
	"context"
	"database/sql"
	"log"
	"time"
)

func StartDraftCleanupScheduler(db *sql.DB) {
	SiteFor(db).Go(func(ctx context.Context) {
		cleanPublishedPostDrafts(db)
		runEvery(ctx, 7*24*time.Hour, func() { cleanPublishedPostDrafts(db) })
	})
}

func cleanPublishedPostDrafts(db *sql.DB) {
	res, err := db.Exec(`
		DELETE FROM post_drafts
		WHERE is_published = 1
		  AND entity_type = 'post'
		  AND date_created < NOW() - INTERVAL 1 MONTH
	`)
	if err != nil {
		log.Printf("Draft cleanup: %v", err)
		return
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		log.Printf("Draft cleanup: deleted %d published post drafts", n)
	}
}
