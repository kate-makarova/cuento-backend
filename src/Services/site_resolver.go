package Services

import (
	"cuento-backend/config"
	"database/sql"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// This build serves exactly one forum, configured from the environment. Every lookup returns it.

const defaultPublicDir = "../frontend"

var (
	theSite    *Site
	jwtKey     []byte
	siteDBConf *config.DBConfig
)

// InitSites connects to the forum's database and creates its site. Call Start on each of
// AllSites before serving.
func InitSites() error {
	cfg := config.LoadDBConfig()
	return initSingleSite(OpenDB(cfg), cfg)
}

// UseSingleSite makes db the database of the only site, for tests that bring their own database.
func UseSingleSite(db *sql.DB) error {
	return initSingleSite(db, config.LoadDBConfig())
}

func initSingleSite(db *sql.DB, dbConfig *config.DBConfig) error {
	key, err := ParseJWTSecret(os.Getenv("JWT_SECRET"))
	if err != nil {
		return err
	}
	theSite = NewSite(siteConfigFromEnv(db))
	jwtKey = key
	siteDBConf = dbConfig
	return nil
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

// TokenKey returns the key that signs and verifies login tokens (JWT_SECRET).
func TokenKey(db *sql.DB) []byte {
	return jwtKey
}

// DatabaseConfig returns the connection settings of db, for backups and restores.
func DatabaseConfig(db *sql.DB) *config.DBConfig {
	return siteDBConf
}
