// Package auth holds accounts and sessions (spec 008): password hashing,
// email and password rules, session tokens and the Postgres repository.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters for new hashes (R2): OWASP's baseline of 19 MiB, t=2, p=1.
const (
	argonMemory  = 19456 // KiB
	argonTime    = 2
	argonThreads = 1
	saltLen      = 16
	keyLen       = 32

	// maxInFlight bounds concurrent hashes so 4 x 19 MiB fits in the pod's
	// 256 MiB limit (R3).
	maxInFlight = 4
)

// ErrMalformedHash means a stored hash isn't a PHC string this package accepts.
var ErrMalformedHash = errors.New("malformed password hash")

// Hasher hashes and verifies passwords with Argon2id, at most maxInFlight at
// a time.
type Hasher struct {
	sem       chan struct{}
	dummyHash string
	// idKey is argon2.IDKey; tests swap it to observe concurrency.
	idKey func(password, salt []byte, time, memory uint32, threads uint8, keyLen uint32) []byte
}

// NewHasher returns a Hasher with its dummy hash for unknown emails (R6)
// computed once, with the same parameters as real hashes.
func NewHasher() (*Hasher, error) {
	h := &Hasher{sem: make(chan struct{}, maxInFlight), idKey: argon2.IDKey}
	dummy, err := h.Hash(context.Background(), "roomlock-dummy-password")
	if err != nil {
		return nil, err
	}
	h.dummyHash = dummy
	return h, nil
}

// acquire takes a semaphore slot, or gives up when ctx ends (R3).
func (h *Hasher) acquire(ctx context.Context) error {
	select {
	case h.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Hasher) release() { <-h.sem }

// Hash returns the PHC string $argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>.
func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	if err := h.acquire(ctx); err != nil {
		return "", err
	}
	key := h.idKey([]byte(password), salt, argonTime, argonMemory, argonThreads, keyLen)
	h.release()
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify reports whether password matches encodedHash. The parameters come
// from the hash itself, so they can be raised later without breaking old
// accounts.
func (h *Hasher) Verify(ctx context.Context, password, encodedHash string) (bool, error) {
	p, err := parsePHC(encodedHash)
	if err != nil {
		return false, err
	}
	if err := h.acquire(ctx); err != nil {
		return false, err
	}
	derived := h.idKey([]byte(password), p.salt, p.time, p.memory, p.threads, uint32(len(p.key))) //nolint:gosec // G115: parsePHC keeps the key at 16 to 64 bytes
	h.release()
	return subtle.ConstantTimeCompare(derived, p.key) == 1, nil
}

// VerifyDummy spends the same time as a real Verify, for logins with an
// unknown email, so response time doesn't reveal which emails exist (R6).
func (h *Hasher) VerifyDummy(ctx context.Context, password string) error {
	_, err := h.Verify(ctx, password, h.dummyHash)
	return err
}

type phc struct {
	memory, time uint32
	threads      uint8
	salt, key    []byte
}

// parsePHC reads and bounds-checks a hash, so a corrupt row can't make
// Verify allocate gigabytes or spin for minutes (R2).
func parsePHC(s string) (phc, error) {
	var p phc
	parts := strings.Split(s, "$")
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, key
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return p, ErrMalformedHash
	}
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return p, ErrMalformedHash
	}
	m, okM := param(params[0], "m=", 8192, 65536)
	t, okT := param(params[1], "t=", 1, 10)
	th, okP := param(params[2], "p=", 1, 4)
	if !okM || !okT || !okP {
		return p, ErrMalformedHash
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) < 16 || len(salt) > 64 {
		return p, ErrMalformedHash
	}
	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(key) < 16 || len(key) > 64 {
		return p, ErrMalformedHash
	}
	return phc{memory: m, time: t, threads: uint8(th), salt: salt, key: key}, nil //nolint:gosec // G115: param keeps th at 1 to 4
}

func param(s, prefix string, lo, hi uint64) (uint32, bool) {
	v, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil || n < lo || n > hi {
		return 0, false
	}
	return uint32(n), true
}
