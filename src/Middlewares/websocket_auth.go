package Middlewares

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

// WebSocketAuthMiddleware extracts the JWT from the "token" query parameter for WebSocket connections.
func WebSocketAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tokenString := c.Query("token")
		if tokenString == "" {
			fmt.Println("WebSocket Auth Failed: No token provided")
			// Abort if no token is provided. A 401 response is a "bad response" for websockets.
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}

		claims, err := ParseToken(c, tokenString)
		if err != nil {
			fmt.Printf("WebSocket Auth Failed: %v\n", err)
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}

		c.Set("user_id", claims.UserID)
		c.Next()
	}
}
