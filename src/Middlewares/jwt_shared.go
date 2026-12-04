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

// errNoTokenKey stops signing and verifying with an empty key: HMAC accepts one, and anyone could
// sign a token that verifies against it.
var errNoTokenKey = errors.New("no login token key")

// SignToken signs claims with the login token key.
func SignToken(c *gin.Context, claims *Claims) (string, error) {
	key := Services.TokenKey(Services.SiteFrom(c).DB)
	if len(key) == 0 {
		return "", errNoTokenKey
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
}

// ParseToken verifies a token with the login token key and returns its claims.
func ParseToken(c *gin.Context, tokenString string) (*Claims, error) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, keyFunc(Services.TokenKey(Services.SiteFrom(c).DB)))
	if err != nil {
		return nil, err
	}
	if !token.Valid {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}

func keyFunc(key []byte) jwt.Keyfunc {
	return func(*jwt.Token) (interface{}, error) {
		if len(key) == 0 {
			return nil, errNoTokenKey
		}
		return key, nil
	}
}
