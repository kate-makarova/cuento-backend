package Services

import "fmt"

// MinJWTSecretLength is the shortest JWT secret accepted: 32 bytes matches the HS256 key size.
const MinJWTSecretLength = 32

// ParseJWTSecret checks a JWT secret. Anyone who knows it can sign a token for any user, so
// there is no default: the backend must not start without a real secret.
func ParseJWTSecret(value string) ([]byte, error) {
	if len(value) < MinJWTSecretLength {
		return nil, fmt.Errorf("JWT_SECRET must be set to at least %d characters (got %d)", MinJWTSecretLength, len(value))
	}
	return []byte(value), nil
}
