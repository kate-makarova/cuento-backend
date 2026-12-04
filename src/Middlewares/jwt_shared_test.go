package Middlewares

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const testJWTSecret = "test-secret-0123456789abcdef0123456789"

func TestLoadJwtKey_FromEnv(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		wantErr bool
	}{
		{"unset is rejected", "", true},
		{"one character short is rejected", strings.Repeat("a", minJWTSecretLength-1), true},
		{"minimum length is accepted", strings.Repeat("a", minJWTSecretLength), false},
		{"long secret is accepted", testJWTSecret, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("JWT_SECRET", tt.env)
			JwtKey = nil
			err := LoadJwtKey()
			if tt.wantErr {
				if err == nil {
					t.Errorf("LoadJwtKey() accepted %q", tt.env)
				}
				if JwtKey != nil {
					t.Errorf("JwtKey = %q after a rejected secret, want nil", JwtKey)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadJwtKey() error = %v", err)
			}
			if string(JwtKey) != tt.env {
				t.Errorf("JwtKey = %q, want %q", JwtKey, tt.env)
			}
		})
	}
}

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

func TestAuthMiddleware_TokenSigningKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", testJWTSecret)
	if err := LoadJwtKey(); err != nil {
		t.Fatalf("LoadJwtKey() error = %v", err)
	}
	r := gin.New()
	r.GET("/protected", AuthMiddleware(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"user_id": c.GetInt("user_id")})
	})

	tests := []struct {
		name       string
		key        []byte
		wantStatus int
	}{
		// The key that was hard-coded in the public repo until 2026-12: it must no longer work.
		{"old hard-coded key is rejected", []byte("your_secret_key"), http.StatusUnauthorized},
		{"other key is rejected", []byte(strings.Repeat("x", minJWTSecretLength)), http.StatusUnauthorized},
		{"configured secret is accepted", []byte(testJWTSecret), http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			req.Header.Set("Authorization", "Bearer "+signTestToken(t, tt.key, 3))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
		})
	}
}
