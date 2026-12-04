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

// SignToken signs claims with the key of the forum the request is for.
func SignToken(c *gin.Context, claims *Claims) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(Services.SiteFrom(c).JWTKey)
}

// ParseToken verifies a token with the key of the forum the request is for, so a token signed by
// another forum is rejected.
func ParseToken(c *gin.Context, tokenString string) (*Claims, error) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(*jwt.Token) (interface{}, error) {
		return Services.SiteFrom(c).JWTKey, nil
	})
	if err != nil {
		return nil, err
	}
	if !token.Valid {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}
