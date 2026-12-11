package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"time"
)

// SessionTTL is the fixed session lifetime (R8).
const SessionTTL = 7 * 24 * time.Hour

// tokenLen is the length of 32 random bytes in unpadded base64url.
const tokenLen = 43

// NewToken returns a new session token for the cookie and the SHA-256 hash
// that Postgres stores instead of it (R8).
func NewToken() (raw string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(raw))
	return raw, sum[:], nil
}

// HashToken returns SHA-256(raw) if raw looks like a token NewToken made
// (^[A-Za-z0-9_-]{43}$), and false otherwise, so a garbage cookie is turned
// away without a database query (R10).
func HashToken(raw string) ([]byte, bool) {
	if len(raw) != tokenLen {
		return nil, false
	}
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return nil, false
		}
	}
	sum := sha256.Sum256([]byte(raw))
	return sum[:], true
}
