package MCP

import (
	"context"
	"cuento-backend/src/Services"
	"database/sql"
	"testing"
)

func TestWithSiteDB(t *testing.T) {
	t.Parallel()
	db := &sql.DB{} // only compared by identity, never queried
	var gotDB *sql.DB
	exec := withSiteDB(func(_ context.Context, _ map[string]any, db *sql.DB) (string, error) {
		gotDB = db
		return "ok", nil
	})

	// A tool call without a forum must fail rather than read some other forum's database.
	if _, err := exec(context.Background(), nil); err == nil {
		t.Error("tool ran without a site in the context")
	}
	if gotDB != nil {
		t.Error("tool function was called without a site")
	}

	site := Services.NewSite(Services.SiteConfig{DB: db})
	out, err := exec(Services.WithSite(context.Background(), site), nil)
	if err != nil || out != "ok" {
		t.Fatalf("exec = %q, %v; want ok, nil", out, err)
	}
	if gotDB != db {
		t.Error("tool did not receive the database of the site in the context")
	}
}
