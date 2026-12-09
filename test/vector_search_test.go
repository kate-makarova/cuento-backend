package test

import (
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"cuento-backend/config"
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
)

// requireQdrant skips the test when no Qdrant server answers at QDRANT_HOST:QDRANT_PORT
// (default localhost:6334), for example `docker run -p 6334:6334 qdrant/qdrant`.
func requireQdrant(t *testing.T) {
	t.Helper()
	cfg := config.LoadQdrantConfig()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), time.Second)
	if err != nil {
		t.Skipf("Qdrant is not reachable at %s:%d: %v", cfg.Host, cfg.Port, err)
	}
	conn.Close()
}

func setAISettings(t *testing.T, f *fixture, key, name string) {
	t.Helper()
	f.exec(t, "UPDATE global_settings SET setting_value = ? WHERE setting_name = 'ai_api_key'", key)
	f.exec(t, "UPDATE global_settings SET setting_value = ? WHERE setting_name = 'ai_name'", name)
}

// waitForVectorSearch polls until vector search of the test site is on (want) or a timeout:
// the settings endpoint sets it up in the background.
func waitForVectorSearch(t *testing.T, want bool) {
	t.Helper()
	site := Services.SiteFor(testDB)
	deadline := time.Now().Add(10 * time.Second)
	for Services.QdrantAvailable(site) != want {
		if time.Now().After(deadline) {
			t.Fatalf("vector search on = %v, want %v", !want, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestInitSiteVectorSearch_FollowsSettings(t *testing.T) {
	requireQdrant(t)
	f := newFixture(t)
	site := Services.SiteFor(f.db)
	t.Cleanup(func() { setAISettings(t, f, "", ""); Services.InitSiteVectorSearch(site) })

	tests := []struct {
		name   string
		key    string
		aiName string
		want   bool
	}{
		{"supported provider with a key", "test-key", "mistral", true},
		{"key removed", "", "mistral", false},
		{"provider without embeddings", "test-key", "anthropic", false},
		{"key added back", "test-key", "openai", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setAISettings(t, f, tt.key, tt.aiName)
			Services.InitSiteVectorSearch(site)
			if got := Services.QdrantAvailable(site); got != tt.want {
				t.Errorf("vector search on = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpdateGlobalSettings_TurnsVectorSearchOnAndOff(t *testing.T) {
	requireQdrant(t)
	f := newFixture(t)
	site := Services.SiteFor(f.db)
	site.SetSuperuserID(f.admin)
	t.Cleanup(func() {
		site.SetSuperuserID(0)
		setAISettings(t, f, "", "")
		Services.InitSiteVectorSearch(site)
	})
	Services.InitSiteVectorSearch(site)
	if Services.QdrantAvailable(site) {
		t.Fatal("vector search is on before any AI key is set")
	}

	on := []Entities.Setting{{SettingName: "ai_name", SettingValue: "mistral"}, {SettingName: "ai_api_key", SettingValue: "test-key"}}
	expectStatus(t, f.do(t, http.MethodPost, "/global-settings/update", f.admin, on), http.StatusOK)
	waitForVectorSearch(t, true)

	// A setting unrelated to embeddings leaves vector search alone.
	other := []Entities.Setting{{SettingName: "site_name", SettingValue: "Renamed"}}
	expectStatus(t, f.do(t, http.MethodPost, "/global-settings/update", f.admin, other), http.StatusOK)
	time.Sleep(200 * time.Millisecond)
	if !Services.QdrantAvailable(site) {
		t.Error("changing site_name turned vector search off")
	}

	off := []Entities.Setting{{SettingName: "ai_api_key", SettingValue: ""}}
	expectStatus(t, f.do(t, http.MethodPost, "/global-settings/update", f.admin, off), http.StatusOK)
	waitForVectorSearch(t, false)
}

func TestUpdateGlobalSettings_AIKeyPermissions(t *testing.T) {
	f := newFixture(t)
	body := []Entities.Setting{{SettingName: "ai_api_key", SettingValue: "test-key"}}

	tests := []struct {
		name   string
		userID int
		want   int
	}{
		{"unauthenticated", 0, http.StatusUnauthorized},
		{"member without the admin role", f.member, http.StatusForbidden},
		{"admin who is not the superuser", f.admin, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectStatus(t, f.do(t, http.MethodPost, "/global-settings/update", tt.userID, body), tt.want)
		})
	}
	if n := f.count(t, "SELECT COUNT(*) FROM global_settings WHERE setting_name = 'ai_api_key' AND setting_value <> ''"); n != 0 {
		t.Errorf("ai_api_key was saved by a refused request")
	}
}
