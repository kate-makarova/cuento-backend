package Middlewares

import (
	"cuento-backend/src/Services"

	"github.com/gin-gonic/gin"
)

const userLocaleKey = "userLocale"

func UserLocaleMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		db := Services.SiteFrom(c).DB
		userID := Services.GetUserIdFromContext(c)
		c.Set(userLocaleKey, Services.GetUserLocale(userID, db))
		c.Next()
	}
}
