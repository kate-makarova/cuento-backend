package Services

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"cuento-backend/src/Websockets"

	"github.com/gin-gonic/gin"
	"github.com/openai/openai-go"
)

// Site is the runtime state of one forum: its database and everything kept in memory or on disk
// for it. Code that serves a forum takes it from SiteFrom(c) in a request or SiteFor(db) elsewhere,
// never from a package-level variable. site_resolver.go decides which sites exist.
type Site struct {
	// Name identifies the forum in logs: f<id> in multi-tenant builds, empty in single-forum.
	Name     string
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

	// superuserID is the user who may manage AI models and backups; 0 means nobody. It can
	// change while the site serves (SetSuperuserID), so it is atomic.
	superuserID atomic.Int64

	// The background jobs started with Go run until Stop cancels ctx.
	ctx     context.Context
	cancel  context.CancelFunc
	jobsMu  sync.Mutex
	stopped bool
	jobs    sync.WaitGroup

	// embedder is replaced when the site's AI settings change; nil while vector search is off.
	embedder          atomic.Pointer[embedder]
	runtimeTemplates  runtimeTemplatesCache
	locales           localeCache
	healthSubscribers healthSubscriberSet
	aiQueueWake       chan struct{}
	filesArchive      filesArchiveJob
}

// SiteConfig holds what differs between sites; NewSite builds the rest.
type SiteConfig struct {
	Name            string
	DB              *sql.DB
	PublicDir       string
	AvatarDir       string // defaults to PublicDir/avatars
	SonicCollection string
	QdrantPrefix    string
	SuperuserID     int
}

// NewSite creates a site with empty in-memory state. Call Start before serving it.
func NewSite(cfg SiteConfig) *Site {
	avatarDir := cfg.AvatarDir
	if avatarDir == "" {
		avatarDir = filepath.Join(cfg.PublicDir, "avatars")
	}
	ctx, cancel := context.WithCancel(context.Background())
	site := &Site{
		Name:              cfg.Name,
		DB:                cfg.DB,
		Hub:               Websockets.NewHub(),
		Activity:          NewUserActivityStorage(),
		Guests:            NewGuestActivityStorage(),
		PublicDir:         cfg.PublicDir,
		AvatarDir:         avatarDir,
		SonicCollection:   cfg.SonicCollection,
		QdrantPrefix:      cfg.QdrantPrefix,
		ctx:               ctx,
		cancel:            cancel,
		healthSubscribers: healthSubscriberSet{ids: map[int]bool{}},
		aiQueueWake:       make(chan struct{}, 1),
	}
	site.superuserID.Store(int64(cfg.SuperuserID))
	return site
}

// InstanceOf names the forum db belongs to for log entries: empty in single-forum builds, and
// when db is not a served forum's.
func InstanceOf(db *sql.DB) string {
	if site := SiteFor(db); site != nil {
		return site.Name
	}
	return ""
}

// Start runs the site's WebSocket hub.
func (s *Site) Start() {
	s.Go(s.Hub.Run)
}

// Go runs job in the background until it returns. ctx is cancelled when the site stops, and
// Stop waits for the job. After Stop, Go starts nothing.
func (s *Site) Go(job func(ctx context.Context)) {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	if s.stopped {
		return
	}
	s.jobs.Add(1)
	go func() {
		defer s.jobs.Done()
		job(s.ctx)
	}()
}

// ErrStopTimeout is returned by Stop when background jobs were still running at the timeout.
var ErrStopTimeout = errors.New("site jobs did not stop in time")

// Stop cancels the site's background jobs and waits up to timeout for them to return. It does
// not close the database.
func (s *Site) Stop(timeout time.Duration) error {
	s.jobsMu.Lock()
	s.stopped = true
	s.jobsMu.Unlock()
	s.cancel()

	done := make(chan struct{})
	go func() {
		s.jobs.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(timeout):
		return ErrStopTimeout
	}
}

// runEvery runs fn every interval until ctx is cancelled. It does not run fn at once.
func runEvery(ctx context.Context, interval time.Duration, fn func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fn()
		}
	}
}

// sleepCtx waits for d and reports false if ctx was cancelled first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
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

// SuperuserID returns the user who may manage AI models and backups; 0 means nobody.
func (s *Site) SuperuserID() int {
	return int(s.superuserID.Load())
}

// SetSuperuserID changes the superuser while the site serves.
func (s *Site) SetSuperuserID(userID int) {
	s.superuserID.Store(int64(userID))
}

// IsSuperuserID reports whether userID is this site's superuser.
func (s *Site) IsSuperuserID(userID int) bool {
	id := s.SuperuserID()
	return id != 0 && userID == id
}

// embedder turns text into vectors for the site's Qdrant collections, with the provider
// configured in the site's settings.
type embedder struct {
	client openai.Client
	model  string
	dims   uint64
}

type runtimeTemplatesCache struct {
	sync.Mutex
	script *CachedPayload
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
