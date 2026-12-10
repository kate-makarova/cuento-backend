package Controllers

import (
	"cuento-backend/src/Services"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// serveCachedPayload sends a payload every page load asks for. Cached briefly, then revalidated in
// the background, so a page load never waits for it once the browser has a copy.
func serveCachedPayload(c *gin.Context, payload *Services.CachedPayload, contentType string) {
	c.Header("Cache-Control", "public, max-age=60, stale-while-revalidate=86400")
	c.Header("ETag", payload.ETag)
	c.Header("Vary", "Accept-Encoding")
	if c.GetHeader("If-None-Match") == payload.ETag {
		c.Status(http.StatusNotModified)
		return
	}
	if strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
		c.Header("Content-Encoding", "gzip")
		c.Data(http.StatusOK, contentType, payload.Gzipped)
		return
	}
	c.Data(http.StatusOK, contentType, payload.Body)
}
