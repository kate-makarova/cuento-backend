package Services

import (
	"database/sql"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// This build serves exactly one forum, configured from the environment. Every lookup returns it.

const defaultPublicDir = "../frontend"

var theSite *Site

// InitSites creates the forum's site. Call Start on each of AllSites before serving.
func InitSites(db *sql.DB) {
	theSite = NewSite(siteConfigFromEnv(db))
}

func siteConfigFromEnv(db *sql.DB) SiteConfig {
	publicDir := strings.TrimRight(os.Getenv("PUBLIC_DIR"), "/")
	if publicDir == "" {
		publicDir = defaultPublicDir
	}
	superuserID, _ := strconv.Atoi(os.Getenv("SUPERUSER_ID"))
	return SiteConfig{
		DB:              db,
		PublicDir:       publicDir,
		AvatarDir:       strings.TrimRight(os.Getenv("LOCAL_IMAGE_DIR"), "/"),
		SonicCollection: "cuento",
		SuperuserID:     superuserID,
	}
}

// ResolveSite returns the site a request is for, or nil if this server has none for it.
func ResolveSite(r *http.Request) *Site {
	return theSite
}

// SiteFor returns the site that owns db.
func SiteFor(db *sql.DB) *Site {
	return theSite
}

// AllSites returns every site this server serves.
func AllSites() []*Site {
	return []*Site{theSite}
}
