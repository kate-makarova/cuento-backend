package Middlewares

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// Registered middleware runs before the route's own middleware and handler, and can stop the
// request before either of them.
func TestRegistered_RunsFirstAndCanAbort(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Start empty: a build may have registered its own middleware already.
	previous := registered
	registered = nil
	t.Cleanup(func() { registered = previous })

	var order []string
	Register(func(c *gin.Context) {
		order = append(order, "registered")
		if c.Query("block") != "" {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "blocked"})
		}
	})
	r := gin.New()
	r.Use(Registered()...)
	r.Use(func(c *gin.Context) { order = append(order, "global") })
	r.GET("/x", func(c *gin.Context) {
		order = append(order, "handler")
		c.Status(http.StatusOK)
	})

	tests := []struct {
		name       string
		url        string
		wantStatus int
		wantOrder  []string
	}{
		{"runs first", "/x", http.StatusOK, []string{"registered", "global", "handler"}},
		{"abort stops the request", "/x?block=1", http.StatusNotFound, []string{"registered"}},
	}
	for _, tt := range tests {
		order = nil
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.url, nil))
		if w.Code != tt.wantStatus {
			t.Errorf("%s: status = %d, want %d", tt.name, w.Code, tt.wantStatus)
		}
		if len(order) != len(tt.wantOrder) {
			t.Errorf("%s: ran %v, want %v", tt.name, order, tt.wantOrder)
			continue
		}
		for i := range order {
			if order[i] != tt.wantOrder[i] {
				t.Errorf("%s: ran %v, want %v", tt.name, order, tt.wantOrder)
				break
			}
		}
	}
}
