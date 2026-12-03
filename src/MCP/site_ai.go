package MCP

import (
	"cuento-backend/src/Services"
	"database/sql"
	"sync"
)

// siteAI is the AI state of one site: its model pool and the users waiting for queue updates.
type siteAI struct {
	poolMu sync.RWMutex
	pool   ModelPool

	subsMu sync.Mutex
	subs   []aiSubscriber
}

var siteAIs sync.Map // *Services.Site -> *siteAI

// aiFor returns the AI state of the site that owns db.
func aiFor(db *sql.DB) *siteAI {
	v, _ := siteAIs.LoadOrStore(Services.SiteFor(db), &siteAI{})
	return v.(*siteAI)
}
