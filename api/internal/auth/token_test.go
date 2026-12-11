package auth

import (
	"bytes"
	"crypto/sha256"
	"regexp"
	"strings"
	"testing"
)

// Spec 008 R8: 32 random bytes as 43 base64url characters; only SHA-256 is stored.
func TestToken_R8_FormatAndHash(t *testing.T) {
	re := regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		raw, hash, err := NewToken()
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString(raw) {
			t.Fatalf("token %q does not match ^[A-Za-z0-9_-]{43}$", raw)
		}
		if seen[raw] {
			t.Fatalf("token %q repeated", raw)
		}
		seen[raw] = true
		want := sha256.Sum256([]byte(raw))
		if !bytes.Equal(hash, want[:]) {
			t.Fatalf("hash is not SHA-256(token)")
		}
		if got, ok := HashToken(raw); !ok || !bytes.Equal(got, hash) {
			t.Fatalf("HashToken(%q) = %x, %v; want %x, true", raw, got, ok, hash)
		}
	}
	for _, bad := range []string{"", strings.Repeat("A", 42), strings.Repeat("A", 44), strings.Repeat("A", 42) + "=", strings.Repeat("A", 42) + "+", strings.Repeat("A", 42) + "/", strings.Repeat("A", 42) + "é"[:1]} {
		if _, ok := HashToken(bad); ok {
			t.Errorf("HashToken(%q) accepted a malformed token", bad)
		}
	}
}
