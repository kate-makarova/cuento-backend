package Middlewares

import (
	"cuento-backend/src/Services"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const testJWTSecret = "test-secret-0123456789abcdef0123456789"

func signTestToken(t *testing.T, key []byte, userID int) string {
	t.Helper()
	claims := &Claims{
		UserID:           userID,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
	if err != nil {
		t.Fatalf("signing token: %v", err)
	}
	return token
}

// routerForSite serves /protected (AuthMiddleware) and /login (SignToken) as the given site.
func routerForSite(site *Services.Site) *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) { Services.SetSite(c, site) })
	r.GET("/protected", AuthMiddleware(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"user_id": c.GetInt("user_id")})
	})
	r.GET("/login", func(c *gin.Context) {
		token, err := SignToken(c, &Claims{
			UserID:           3,
			RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.String(http.StatusOK, token)
	})
	return r
}

func getWithToken(r *gin.Engine, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestAuthMiddleware_TokenSigningKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := routerForSite(Services.NewSite(Services.SiteConfig{JWTKey: []byte(testJWTSecret)}))

	tests := []struct {
		name       string
		key        []byte
		wantStatus int
	}{
		// The key that was hard-coded in the public repo until 2026-12: it must no longer work.
		{"old hard-coded key is rejected", []byte("your_secret_key"), http.StatusUnauthorized},
		{"other key is rejected", []byte(strings.Repeat("x", Services.MinJWTSecretLength)), http.StatusUnauthorized},
		{"site's key is accepted", []byte(testJWTSecret), http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if w := getWithToken(r, signTestToken(t, tt.key, 3)); w.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
		})
	}
}

// A login token issued by one forum must not authenticate on another forum.
func TestSignToken_OnlyValidOnIssuingSite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	siteA := routerForSite(Services.NewSite(Services.SiteConfig{JWTKey: []byte(strings.Repeat("a", 32))}))
	siteB := routerForSite(Services.NewSite(Services.SiteConfig{JWTKey: []byte(strings.Repeat("b", 32))}))

	w := httptest.NewRecorder()
	siteA.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("login on site A: status %d, body %s", w.Code, w.Body.String())
	}
	token := w.Body.String()

	if w := getWithToken(siteA, token); w.Code != http.StatusOK {
		t.Errorf("site A rejected its own token: status %d", w.Code)
	}
	if w := getWithToken(siteB, token); w.Code != http.StatusUnauthorized {
		t.Errorf("site B accepted site A's token: status %d, want 401", w.Code)
	}
}
