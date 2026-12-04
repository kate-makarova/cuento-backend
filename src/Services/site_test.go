package Services

import (
	"context"
	"net/http/httptest"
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
			if site.SuperuserID != tt.wantSuperuser {
				t.Errorf("SuperuserID = %d, want %d", site.SuperuserID, tt.wantSuperuser)
			}
			if site.SonicCollection != "cuento" {
				t.Errorf("SonicCollection = %q, want cuento", site.SonicCollection)
			}
		})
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

	a.Guests.UpdateLocation("guest-fingerprint", "home", "")
	if b.Guests.Count() != 0 || a.Guests.Count() != 1 {
		t.Errorf("guests: a=%d b=%d, want a=1 b=0", a.Guests.Count(), b.Guests.Count())
	}

	a.SubscribeHealth(7)
	if ids := b.healthSubscriberIDs(); len(ids) != 0 {
		t.Errorf("site b health subscribers = %v, want none", ids)
	}

	a.runtimeTemplates.script = &RuntimeTemplatesScript{ETag: "a"}
	if b.runtimeTemplates.script != nil {
		t.Error("site b shares site a's runtime templates cache")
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
	InitSites(nil)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/board/info", nil)
	if got := SiteFrom(c); got != theSite {
		t.Errorf("SiteFrom without a site attached = %p, want the resolver's site %p", got, theSite)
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
