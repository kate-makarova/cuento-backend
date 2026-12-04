package Middlewares

import (
	"strings"

	"github.com/gin-gonic/gin"
)

func OptionalAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.Next()
			return
		}

		tokenString := strings.TrimPrefix(authHeader, "Bearer ")
		if tokenString == authHeader {
			// Header format invalid, treat as unauthenticated
			c.Next()
			return
		}

		claims, err := ParseToken(c, tokenString)
		if err != nil {
			// Token invalid, treat as unauthenticated
			c.Next()
			return
		}

		c.Set("username", claims.Username)
		c.Set("user_id", claims.UserID)
		c.Next()
	}
}
