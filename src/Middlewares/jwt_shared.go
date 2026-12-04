package Middlewares

import (
	"fmt"
	"os"

	"github.com/golang-jwt/jwt/v5"
)

// minJWTSecretLength is the shortest JWT_SECRET accepted: 32 bytes matches the HS256 key size.
const minJWTSecretLength = 32

// JwtKey signs and verifies JWT tokens. LoadJwtKey sets it from JWT_SECRET at startup.
var JwtKey []byte

// LoadJwtKey reads JWT_SECRET into JwtKey. Anyone who knows the key can sign a token for any
// user, so there is no default: the backend must not start without a real secret.
func LoadJwtKey() error {
	key, err := parseJwtSecret(os.Getenv("JWT_SECRET"))
	if err != nil {
		return err
	}
	JwtKey = key
	return nil
}

func parseJwtSecret(value string) ([]byte, error) {
	if len(value) < minJWTSecretLength {
		return nil, fmt.Errorf("JWT_SECRET must be set to at least %d characters (got %d)", minJWTSecretLength, len(value))
	}
	return []byte(value), nil
}

// Claims defines the structure of the JWT claims.
type Claims struct {
	Username string `json:"username"`
	UserID   int    `json:"user_id"`
	jwt.RegisteredClaims
}
