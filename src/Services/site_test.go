package Services

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSiteConfigFromEnv(t *testing.T) {
	tests := []struct {
		name          string
		publicDir     string
		imageDir      string
		superuser     string
		wantPublicDir string
		wantAvatarDir string
		wantSuperuser int
	}{
		{"defaults", "", "", "", "../frontend", "../frontend/avatars", 0},
		{"PUBLIC_DIR without trailing slash", "/srv/www/public/", "", "", "/srv/www/public", "/srv/www/public/avatars", 0},
		{"LOCAL_IMAGE_DIR overrides avatars", "/srv/www/public", "/data/avatars/", "", "/srv/www/public", "/data/avatars", 0},
		{"SUPERUSER_ID", "", "", "3", "../frontend", "../frontend/avatars", 3},
		{"invalid SUPERUSER_ID means nobody", "", "", "abc", "../frontend", "../frontend/avatars", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PUBLIC_DIR", tt.publicDir)
			t.Setenv("LOCAL_IMAGE_DIR", tt.imageDir)
			t.Setenv("SUPERUSER_ID", tt.superuser)
			site := NewSite(siteConfigFromEnv(nil))
			if site.PublicDir != tt.wantPublicDir {
				t.Errorf("PublicDir = %q, want %q", site.PublicDir, tt.wantPublicDir)
			}
			if site.AvatarDir != tt.wantAvatarDir {
				t.Errorf("AvatarDir = %q, want %q", site.AvatarDir, tt.wantAvatarDir)
			}
			if site.SuperuserID() != tt.wantSuperuser {
				t.Errorf("SuperuserID = %d, want %d", site.SuperuserID(), tt.wantSuperuser)
			}
			if site.SonicCollection != "cuento" {
				t.Errorf("SonicCollection = %q, want cuento", site.SonicCollection)
			}
		})
	}
}

const testJWTSecret = "test-secret-0123456789abcdef0123456789"

func TestParseJWTSecret(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"unset is rejected", "", true},
		{"one character short is rejected", strings.Repeat("a", MinJWTSecretLength-1), true},
		{"minimum length is accepted", strings.Repeat("a", MinJWTSecretLength), false},
		{"long secret is accepted", testJWTSecret, false},
	}
	for _, tt := range tests {
		key, err := ParseJWTSecret(tt.value)
		if tt.wantErr {
			if err == nil || key != nil {
				t.Errorf("%s: ParseJWTSecret(%q) = %q, %v; want an error", tt.name, tt.value, key, err)
			}
			continue
		}
		if err != nil || string(key) != tt.value {
			t.Errorf("%s: ParseJWTSecret(%q) = %q, %v", tt.name, tt.value, key, err)
		}
	}
}

// Login tokens are signed with JWT_SECRET, and backups use the DB_* connection settings.
func TestUseSingleSite_TokenKeyAndDatabaseConfig(t *testing.T) {
	t.Setenv("JWT_SECRET", testJWTSecret)
	t.Setenv("DB_NAME", "forum_db")
	t.Setenv("DB_USER", "forum_user")
	if err := UseSingleSite(nil); err != nil {
		t.Fatal(err)
	}
	if got := string(TokenKey(nil)); got != testJWTSecret {
		t.Errorf("TokenKey = %q, want JWT_SECRET", got)
	}
	if cfg := DatabaseConfig(nil); cfg == nil || cfg.Name != "forum_db" || cfg.User != "forum_user" {
		t.Errorf("DatabaseConfig = %+v, want name forum_db, user forum_user", cfg)
	}
}

// The backend must refuse to start rather than run with a guessable key.
func TestUseSingleSite_RequiresJWTSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	if err := UseSingleSite(nil); err == nil {
		t.Error("UseSingleSite succeeded without JWT_SECRET")
	}
}

// Two forums on one server must never see each other's users, guests, subscribers or caches.
func TestNewSite_StateIsSeparate(t *testing.T) {
	t.Parallel()
	a := NewSite(SiteConfig{PublicDir: "/a", SonicCollection: "f1", QdrantPrefix: "f1_", SuperuserID: 2})
	b := NewSite(SiteConfig{PublicDir: "/b", SonicCollection: "f2", QdrantPrefix: "f2_", SuperuserID: 5})

	a.Activity.AddUser(7, "alice")
	a.Activity.UpdateUserLocation(nil, 7, "home", "")
	if got := len(b.Activity.GetActiveUsers()); got != 0 {
		t.Errorf("site b sees %d active users added to site a", got)
	}
	if got := len(a.Activity.GetActiveUsers()); got != 1 {
		t.Errorf("site a has %d active users, want 1", got)
	}

	a.Guests.UpdateLocation("guest-fingerprint", "home", "", BotInfo{})
	aGuests, _ := a.Guests.Counts()
	bGuests, _ := b.Guests.Counts()
	if bGuests != 0 || aGuests != 1 {
		t.Errorf("guests: a=%d b=%d, want a=1 b=0", aGuests, bGuests)
	}

	a.SubscribeHealth(7)
	if ids := b.healthSubscriberIDs(); len(ids) != 0 {
		t.Errorf("site b health subscribers = %v, want none", ids)
	}

	a.runtimeTemplates.script = &CachedPayload{ETag: "a"}
	if b.runtimeTemplates.script != nil {
		t.Error("site b shares site a's runtime templates cache")
	}

	a.locales.script = &CachedPayload{ETag: "a"}
	if b.locales.script != nil {
		t.Error("site b shares site a's locales cache")
	}

	a.WakeAIQueue()
	select {
	case <-b.AIQueueWakeups():
		t.Error("waking site a's AI queue woke site b's worker")
	default:
	}

	if a.Hub == b.Hub {
		t.Error("sites share a WebSocket hub")
	}
	if got := b.QdrantCollection("posts"); got != "f2_posts" {
		t.Errorf("QdrantCollection = %q, want f2_posts", got)
	}
	if !a.IsSuperuserID(2) || a.IsSuperuserID(5) || !b.IsSuperuserID(5) {
		t.Error("superuser of one site is treated as superuser of the other")
	}
}

func TestNewSite_NoSuperuser(t *testing.T) {
	t.Parallel()
	site := NewSite(SiteConfig{})
	if site.IsSuperuserID(0) {
		t.Error("user 0 is superuser when SuperuserID is unset")
	}
}

func TestWakeAIQueue_NeverBlocks(t *testing.T) {
	t.Parallel()
	site := NewSite(SiteConfig{})
	site.WakeAIQueue()
	site.WakeAIQueue() // the worker has not read the first signal yet: must not block
	select {
	case <-site.AIQueueWakeups():
	default:
		t.Fatal("no wake-up signal delivered")
	}
	select {
	case <-site.AIQueueWakeups():
		t.Error("two wake-ups were queued; one pending signal is enough")
	default:
	}
}

func TestSiteFrom(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", testJWTSecret)
	if err := UseSingleSite(nil); err != nil {
		t.Fatal(err)
	}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/board/info", nil)
	if got := SiteFrom(c); got != AllSites()[0] {
		t.Errorf("SiteFrom without a site attached = %p, want the resolver's site %p", got, AllSites()[0])
	}

	other := NewSite(SiteConfig{})
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest("GET", "/board/info", nil)
	SetSite(c2, other)
	if got := SiteFrom(c2); got != other {
		t.Errorf("SiteFrom = %p, want the attached site %p", got, other)
	}
}

func TestSiteFromContext(t *testing.T) {
	t.Parallel()
	if got := SiteFromContext(context.Background()); got != nil {
		t.Errorf("SiteFromContext of a bare context = %p, want nil", got)
	}
	site := NewSite(SiteConfig{})
	if got := SiteFromContext(WithSite(context.Background(), site)); got != site {
		t.Errorf("SiteFromContext = %p, want %p", got, site)
	}
}
