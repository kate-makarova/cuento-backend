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

// tokenRouter serves /protected (AuthMiddleware) and /login (SignToken) for a forum whose
// JWT_SECRET is testJWTSecret.
func tokenRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", testJWTSecret)
	if err := Services.UseSingleSite(nil); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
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
	r := tokenRouter(t)

	tests := []struct {
		name       string
		key        []byte
		wantStatus int
	}{
		// The key that was hard-coded in the public repo until 2026-12: it must no longer work.
		{"old hard-coded key is rejected", []byte("your_secret_key"), http.StatusUnauthorized},
		{"other key is rejected", []byte(strings.Repeat("x", Services.MinJWTSecretLength)), http.StatusUnauthorized},
		{"JWT_SECRET is accepted", []byte(testJWTSecret), http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if w := getWithToken(r, signTestToken(t, tt.key, 3)); w.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
		})
	}
}

// A token from SignToken is accepted by AuthMiddleware.
func TestSignToken_AcceptedByAuthMiddleware(t *testing.T) {
	r := tokenRouter(t)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("login: status %d, body %s", w.Code, w.Body.String())
	}
	if w := getWithToken(r, w.Body.String()); w.Code != http.StatusOK {
		t.Errorf("AuthMiddleware rejected a token from SignToken: status %d", w.Code)
	}
}

// With no key configured, a token signed with an empty key must not verify.
func TestKeyFunc_RejectsEmptyKey(t *testing.T) {
	t.Parallel()
	forged := signTestToken(t, []byte{}, 1)
	for _, key := range [][]byte{nil, {}} {
		if _, err := jwt.ParseWithClaims(forged, &Claims{}, keyFunc(key)); err == nil {
			t.Errorf("token signed with an empty key verified against key %q", key)
		}
	}
	if _, err := jwt.ParseWithClaims(signTestToken(t, []byte(testJWTSecret), 1), &Claims{}, keyFunc([]byte(testJWTSecret))); err != nil {
		t.Errorf("valid token rejected: %v", err)
	}
}
