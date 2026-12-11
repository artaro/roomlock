package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

func newTestHasher(t *testing.T) *Hasher {
	t.Helper()
	h, err := NewHasher()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// Spec 008 R2: PHC format, unique salts, verify, and rejection of malformed
// or out-of-bounds hashes.
func TestPassword_R2_Argon2idHashAndVerify(t *testing.T) {
	h := newTestHasher(t)
	ctx := context.Background()

	a, err := h.Hash(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.Hash(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	phcRe := regexp.MustCompile(`^\$argon2id\$v=19\$m=19456,t=2,p=1\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`)
	for _, s := range []string{a, b} {
		if !phcRe.MatchString(s) {
			t.Errorf("hash %q is not $argon2id$v=19$m=19456,t=2,p=1$<16-byte salt>$<32-byte key> in RawStdEncoding", s)
		}
	}
	if a == b {
		t.Error("two hashes of the same password are equal: salts are not unique")
	}

	if ok, err := h.Verify(ctx, "correct horse battery", a); err != nil || !ok {
		t.Errorf("Verify(right password) = %v, %v; want true, nil", ok, err)
	}
	for _, wrong := range []string{"correct horse batterY", "", "correct horse battery "} {
		if ok, err := h.Verify(ctx, wrong, a); err != nil || ok {
			t.Errorf("Verify(%q) = %v, %v; want false, nil", wrong, ok, err)
		}
	}

	// Parameters are read from the hash: an older, cheaper hash still verifies.
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte("old password!"), salt, 1, 8192, 1, 32)
	old := "$argon2id$v=19$m=8192,t=1,p=1$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key)
	if ok, err := h.Verify(ctx, "old password!", old); err != nil || !ok {
		t.Errorf("Verify(hash with m=8192,t=1) = %v, %v; want true, nil", ok, err)
	}

	parts := strings.Split(a, "$")
	s16 := base64.RawStdEncoding.EncodeToString(make([]byte, 16))
	s65 := base64.RawStdEncoding.EncodeToString(make([]byte, 65))
	k15 := base64.RawStdEncoding.EncodeToString(make([]byte, 15))
	with := func(params string) string { return "$argon2id$v=19$" + params + "$" + parts[4] + "$" + parts[5] }
	malformed := map[string]string{
		"empty":             "",
		"argon2i":           strings.Replace(a, "argon2id", "argon2i", 1),
		"version 16":        strings.Replace(a, "v=19", "v=16", 1),
		"missing key":       strings.Join(parts[:5], "$"),
		"extra field":       a + "$x",
		"m too small":       with("m=8191,t=2,p=1"),
		"m too large":       with("m=65537,t=2,p=1"),
		"t zero":            with("m=19456,t=0,p=1"),
		"t too large":       with("m=19456,t=11,p=1"),
		"p zero":            with("m=19456,t=2,p=0"),
		"p too large":       with("m=19456,t=2,p=5"),
		"params reordered":  with("t=2,m=19456,p=1"),
		"negative m":        with("m=-1,t=2,p=1"),
		"padded salt":       "$argon2id$v=19$m=19456,t=2,p=1$" + parts[4] + "==$" + parts[5],
		"salt too short":    "$argon2id$v=19$m=19456,t=2,p=1$" + k15 + "$" + parts[5],
		"salt too long":     "$argon2id$v=19$m=19456,t=2,p=1$" + s65 + "$" + parts[5],
		"key too short":     "$argon2id$v=19$m=19456,t=2,p=1$" + s16 + "$" + k15,
		"url-safe alphabet": "$argon2id$v=19$m=19456,t=2,p=1$" + "____________________-w" + "$" + parts[5],
	}
	for name, s := range malformed {
		if ok, err := h.Verify(ctx, "correct horse battery", s); !errors.Is(err, ErrMalformedHash) || ok {
			t.Errorf("%s: Verify = %v, %v; want false, ErrMalformedHash", name, ok, err)
		}
	}

	// The dummy hash has the real parameters, so unknown emails cost the same (R6).
	if !phcRe.MatchString(h.dummyHash) {
		t.Errorf("dummy hash %q does not use m=19456,t=2,p=1", h.dummyHash)
	}
	if err := h.VerifyDummy(ctx, "anything"); err != nil {
		t.Errorf("VerifyDummy: %v", err)
	}
}

// Spec 008 R3: at most 4 hashes run at once, and a caller waiting for a slot
// gives up when its context ends.
func TestHasher_R3_SemaphoreRespectsLimitAndContext(t *testing.T) {
	h := newTestHasher(t)
	var active, peak atomic.Int32
	h.idKey = func(password, salt []byte, time_, memory uint32, threads uint8, keyLen uint32) []byte {
		n := active.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
		return make([]byte, keyLen)
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var err error
			if i%2 == 0 {
				_, err = h.Hash(context.Background(), "password1234")
			} else {
				_, err = h.Verify(context.Background(), "password1234", h.dummyHash)
			}
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if got := peak.Load(); got != maxInFlight {
		t.Errorf("peak concurrent hashes = %d, want %d", got, maxInFlight)
	}

	// Fill every slot, then a cancelled caller returns at once.
	for i := 0; i < maxInFlight; i++ {
		h.sem <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := h.Verify(ctx, "password1234", h.dummyHash); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Verify with full semaphore = %v, want context.DeadlineExceeded", err)
	}
	if _, err := h.Hash(ctx, "password1234"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Hash with full semaphore = %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("waiting callers took %v to give up", d)
	}
}
