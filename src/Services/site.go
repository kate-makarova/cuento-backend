package Services

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"

	"cuento-backend/config"
	"cuento-backend/src/Websockets"

	"github.com/gin-gonic/gin"
	"github.com/openai/openai-go"
)

// Site is the runtime state of one forum: its database and everything kept in memory or on disk
// for it. Code that serves a forum takes it from SiteFrom(c) in a request or SiteFor(db) elsewhere,
// never from a package-level variable. site_resolver.go decides which sites exist.
type Site struct {
	DB       *sql.DB
	Hub      *Websockets.Hub
	Activity *UserActivityStorage
	Guests   *GuestActivityStorage

	// PublicDir is the directory the forum's uploaded files are written to and served from:
	// main_style.css, custom_style.css, favicon.ico, assets/, reactions/.
	PublicDir string
	// AvatarDir holds locally stored avatar images.
	AvatarDir string

	SonicCollection string
	// QdrantPrefix is prepended to search bucket names to form Qdrant collection names.
	QdrantPrefix string

	// SuperuserID is the user who may manage AI models and backups; 0 means nobody.
	SuperuserID int

	// JWTKey signs and verifies the forum's login tokens. A token signed for one forum must not
	// be accepted by another, so every site has its own key.
	JWTKey []byte
	// DBConfig is the connection the forum's DB was opened with; backups and restores use it.
	DBConfig *config.DBConfig

	embedder          embedder
	runtimeTemplates  runtimeTemplatesCache
	healthSubscribers healthSubscriberSet
	aiQueueWake       chan struct{}
}

// SiteConfig holds what differs between sites; NewSite builds the rest.
type SiteConfig struct {
	DB              *sql.DB
	PublicDir       string
	AvatarDir       string // defaults to PublicDir/avatars
	SonicCollection string
	QdrantPrefix    string
	SuperuserID     int
	JWTKey          []byte
	DBConfig        *config.DBConfig
}

// NewSite creates a site with empty in-memory state. Call Start before serving it.
func NewSite(cfg SiteConfig) *Site {
	avatarDir := cfg.AvatarDir
	if avatarDir == "" {
		avatarDir = filepath.Join(cfg.PublicDir, "avatars")
	}
	return &Site{
		DB:                cfg.DB,
		Hub:               Websockets.NewHub(),
		Activity:          NewUserActivityStorage(),
		Guests:            NewGuestActivityStorage(),
		PublicDir:         cfg.PublicDir,
		AvatarDir:         avatarDir,
		SonicCollection:   cfg.SonicCollection,
		QdrantPrefix:      cfg.QdrantPrefix,
		SuperuserID:       cfg.SuperuserID,
		JWTKey:            cfg.JWTKey,
		DBConfig:          cfg.DBConfig,
		healthSubscribers: healthSubscriberSet{ids: map[int]bool{}},
		aiQueueWake:       make(chan struct{}, 1),
	}
}

// Start runs the site's WebSocket hub.
func (s *Site) Start() {
	go s.Hub.Run()
}

// WakeAIQueue tells the site's AI queue worker that a task was enqueued. It never blocks.
func (s *Site) WakeAIQueue() {
	select {
	case s.aiQueueWake <- struct{}{}:
	default:
	}
}

// AIQueueWakeups delivers WakeAIQueue signals to the site's AI queue worker.
func (s *Site) AIQueueWakeups() <-chan struct{} {
	return s.aiQueueWake
}

// QdrantCollection returns the Qdrant collection name for a search bucket.
func (s *Site) QdrantCollection(bucket string) string {
	return s.QdrantPrefix + bucket
}

// IsSuperuserID reports whether userID is this site's superuser.
func (s *Site) IsSuperuserID(userID int) bool {
	return s.SuperuserID != 0 && userID == s.SuperuserID
}

// embedder turns text into vectors for the site's Qdrant collections, with the provider
// configured in the site's settings. Unset (ready == false) when vector search is unavailable.
type embedder struct {
	client openai.Client
	model  string
	dims   uint64
	ready  bool
}

type runtimeTemplatesCache struct {
	sync.Mutex
	script *RuntimeTemplatesScript
}

type healthSubscriberSet struct {
	sync.Mutex
	ids map[int]bool
}

const siteContextKey = "site"

type siteCtxKey struct{}

// SiteFrom returns the site a request belongs to.
func SiteFrom(c *gin.Context) *Site {
	if v, ok := c.Get(siteContextKey); ok {
		return v.(*Site)
	}
	site := ResolveSite(c.Request)
	c.Set(siteContextKey, site)
	return site
}

// SetSite attaches a site to a request; SiteFrom returns it from then on.
func SetSite(c *gin.Context, site *Site) {
	c.Set(siteContextKey, site)
}

// WithSite returns a context that carries site, for work that runs outside a request
// (AI tools, background tasks).
func WithSite(ctx context.Context, site *Site) context.Context {
	return context.WithValue(ctx, siteCtxKey{}, site)
}

// SiteFromContext returns the site WithSite stored in ctx, or nil.
func SiteFromContext(ctx context.Context) *Site {
	site, _ := ctx.Value(siteCtxKey{}).(*Site)
	return site
}
