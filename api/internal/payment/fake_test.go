package payment

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The fake's ledger survives seed -reset, so this test needs no catalog
// lock: it uses its own keys and deletes its rows by key prefix.
func newFake(t *testing.T) (*Fake, *pgxpool.Pool, string) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("fake-test-%d-", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM fake_provider_refunds WHERE idempotency_key LIKE $1 || '%'`, prefix)
		_, _ = pool.Exec(ctx, `DELETE FROM fake_provider_charges WHERE idempotency_key LIKE $1 || '%'`, prefix)
		pool.Close()
	})
	return NewFake(pool), pool, prefix
}

// Spec 010 R9: each token's behaviour, idempotent replays and mismatches,
// and the refund rules.
func TestFakeProvider_R9_TokensAndIdempotency(t *testing.T) {
	fake, pool, prefix := newFake(t)
	ctx := context.Background()
	rows := func(table, key string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM `+table+` WHERE idempotency_key = $1`, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	charge := func(key, method, amount string) (Charge, error) {
		return fake.Charge(ctx, ChargeRequest{IdempotencyKey: prefix + key, PaymentMethod: method, Amount: amount, Currency: "THB"})
	}

	for _, tc := range []struct {
		method string
		status ChargeStatus
		code   string
	}{
		{TokenOK, ChargeSucceeded, ""},
		{TokenDeclined, ChargeDeclined, DeclineCardDeclined},
		{TokenInsufficientFunds, ChargeDeclined, DeclineInsufficientFunds},
		{"pm_card_whatever", ChargeDeclined, DeclineInvalidPaymentMethod},
	} {
		first, err := charge(tc.method, tc.method, "100.00")
		if err != nil || first.Status != tc.status || first.DeclineCode != tc.code || first.Ref == "" {
			t.Errorf("%s: %+v, %v", tc.method, first, err)
		}
		again, err := charge(tc.method, tc.method, "100.00")
		if err != nil || again != first || rows("fake_provider_charges", prefix+tc.method) != 1 {
			t.Errorf("%s replay: %+v, %v; first %+v", tc.method, again, err, first)
		}
	}

	if _, err := charge("down", TokenProviderDown, "100.00"); !errors.Is(err, ErrUnavailable) || rows("fake_provider_charges", prefix+"down") != 0 {
		t.Errorf("%s: %v", TokenProviderDown, err)
	}

	// pm_card_timeout records the charge, then blocks until the deadline.
	tctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	start := time.Now()
	_, err := fake.Charge(tctx, ChargeRequest{IdempotencyKey: prefix + "timeout", PaymentMethod: TokenTimeout, Amount: "100.00", Currency: "THB"})
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) < 50*time.Millisecond {
		t.Errorf("timeout: %v after %v", err, time.Since(start))
	}
	lost, err := charge("timeout", TokenTimeout, "100.00")
	if err != nil || lost.Status != ChargeSucceeded || rows("fake_provider_charges", prefix+"timeout") != 1 {
		t.Errorf("timeout replay: %+v, %v", lost, err)
	}

	// Same key, different request.
	for name, req := range map[string]ChargeRequest{
		"amount":   {IdempotencyKey: prefix + TokenOK, PaymentMethod: TokenOK, Amount: "100.01", Currency: "THB"},
		"method":   {IdempotencyKey: prefix + TokenOK, PaymentMethod: TokenDeclined, Amount: "100.00", Currency: "THB"},
		"currency": {IdempotencyKey: prefix + TokenOK, PaymentMethod: TokenOK, Amount: "100.00", Currency: "USD"},
	} {
		if _, err := fake.Charge(ctx, req); !errors.Is(err, ErrIdempotencyMismatch) {
			t.Errorf("mismatched %s: %v", name, err)
		}
	}
	if same, err := charge(TokenOK, TokenOK, "100.0"); err != nil || same.Status != ChargeSucceeded {
		t.Errorf("same amount written differently: %+v, %v", same, err)
	}

	// Refunds.
	ok, _ := charge(TokenOK, TokenOK, "100.00")
	declined, _ := charge(TokenDeclined, TokenDeclined, "100.00")
	refund := func(key, ref, amount string) (Refund, error) {
		return fake.Refund(ctx, RefundRequest{IdempotencyKey: prefix + key, ChargeRef: ref, Amount: amount})
	}
	if _, err := refund("too-much", ok.Ref, "100.01"); !errors.Is(err, ErrNotRefundable) {
		t.Errorf("refund above the charge: %v", err)
	}
	if _, err := refund("declined", declined.Ref, "1.00"); !errors.Is(err, ErrNotRefundable) {
		t.Errorf("refund of a declined charge: %v", err)
	}
	for _, ref := range []string{"ch_fake_0", "ch_fake_x", "re_fake_1", ""} {
		if _, err := refund("bad-ref", ref, "1.00"); !errors.Is(err, ErrNotRefundable) {
			t.Errorf("refund of %q: %v", ref, err)
		}
	}
	first, err := refund("full", ok.Ref, "100.00")
	if err != nil || first.Ref == "" {
		t.Fatalf("refund: %+v, %v", first, err)
	}
	again, err := refund("full", ok.Ref, "100.00")
	if err != nil || again != first || rows("fake_provider_refunds", prefix+"full") != 1 {
		t.Errorf("refund replay: %+v, %v", again, err)
	}
	if _, err := refund("full", ok.Ref, "50.00"); !errors.Is(err, ErrIdempotencyMismatch) {
		t.Errorf("refund key reused with another amount: %v", err)
	}
}
