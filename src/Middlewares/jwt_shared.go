package Middlewares

import (
	"cuento-backend/src/Services"
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// Claims defines the structure of the JWT claims.
type Claims struct {
	Username string `json:"username"`
	UserID   int    `json:"user_id"`
	jwt.RegisteredClaims
}

// SignToken signs claims with the login token key.
func SignToken(c *gin.Context, claims *Claims) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(Services.TokenKey(Services.SiteFrom(c).DB))
}

// ParseToken verifies a token with the login token key and returns its claims.
func ParseToken(c *gin.Context, tokenString string) (*Claims, error) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(*jwt.Token) (interface{}, error) {
		return Services.TokenKey(Services.SiteFrom(c).DB), nil
	})
	if err != nil {
		return nil, err
	}
	if !token.Valid {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}
