package payment

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Test tokens understood by Fake (spec 010 R9, section 6.4).
const (
	TokenOK                = "pm_card_ok"
	TokenDeclined          = "pm_card_declined"
	TokenInsufficientFunds = "pm_card_insufficient_funds"
	TokenTimeout           = "pm_card_timeout"
	TokenProviderDown      = "pm_provider_down"
)

// DB is the subset of pgx Fake needs; *pgxpool.Pool satisfies it.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Fake is a payment provider whose ledger is the fake_provider_* tables.
// It writes with single statements on its own connections, never inside a
// caller's transaction, as a real provider's database would be (R9). The
// ledger lives in Postgres so a charge survives a restart and is seen by
// both pods of a rolling deploy.
type Fake struct {
	db DB
}

// NewFake returns a Fake backed by db.
func NewFake(db DB) *Fake { return &Fake{db: db} }

func chargeOutcome(method string) (ChargeStatus, string) {
	switch method {
	case TokenOK, TokenTimeout:
		return ChargeSucceeded, ""
	case TokenDeclined:
		return ChargeDeclined, DeclineCardDeclined
	case TokenInsufficientFunds:
		return ChargeDeclined, DeclineInsufficientFunds
	default:
		return ChargeDeclined, DeclineInvalidPaymentMethod
	}
}

// Charge records one charge per idempotency key and returns it. A repeated
// key returns the stored charge at once. pm_card_timeout loses its first
// answer: it records a successful charge, then waits for ctx to end.
func (f *Fake) Charge(ctx context.Context, req ChargeRequest) (Charge, error) {
	if req.PaymentMethod == TokenProviderDown {
		return Charge{}, ErrUnavailable
	}
	// A known key answers from the ledger before the insert, so a request
	// the table's CHECKs would refuse (another currency) still gets
	// ErrIdempotencyMismatch. ON CONFLICT below covers the race.
	if c, err := f.storedCharge(ctx, req); !errors.Is(err, pgx.ErrNoRows) {
		return c, err
	}
	status, code := chargeOutcome(req.PaymentMethod)
	var id int64
	err := f.db.QueryRow(ctx, `
		INSERT INTO fake_provider_charges (idempotency_key, payment_method, amount, currency, status, decline_code)
		VALUES ($1, $2, $3::numeric, $4, $5, NULLIF($6, ''))
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING id`,
		req.IdempotencyKey, req.PaymentMethod, req.Amount, req.Currency, string(status), code).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return f.storedCharge(ctx, req)
	}
	if err != nil {
		return Charge{}, err
	}
	if req.PaymentMethod == TokenTimeout {
		<-ctx.Done() // the charge happened; the answer is lost
		return Charge{}, ctx.Err()
	}
	return Charge{Ref: chargeRef(id), Status: status, DeclineCode: code}, nil
}

func (f *Fake) storedCharge(ctx context.Context, req ChargeRequest) (Charge, error) {
	var id int64
	var status, code string
	var same bool
	err := f.db.QueryRow(ctx, `
		SELECT id, status, COALESCE(decline_code, ''),
		       payment_method = $2 AND amount = $3::numeric AND currency = $4 AS same
		FROM fake_provider_charges WHERE idempotency_key = $1`,
		req.IdempotencyKey, req.PaymentMethod, req.Amount, req.Currency).Scan(&id, &status, &code, &same)
	if err != nil {
		return Charge{}, err
	}
	if !same {
		return Charge{}, ErrIdempotencyMismatch
	}
	return Charge{Ref: chargeRef(id), Status: ChargeStatus(status), DeclineCode: code}, nil
}

// Refund records one refund per idempotency key, only for a succeeded
// charge and at most its amount.
func (f *Fake) Refund(ctx context.Context, req RefundRequest) (Refund, error) {
	chargeID, ok := parseRef(req.ChargeRef, "ch_fake_")
	if !ok {
		return Refund{}, ErrNotRefundable
	}
	var id int64
	err := f.db.QueryRow(ctx, `
		INSERT INTO fake_provider_refunds (charge_id, idempotency_key, amount)
		SELECT id, $2, $3::numeric FROM fake_provider_charges
		WHERE id = $1 AND status = 'succeeded' AND amount >= $3::numeric
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING id`, chargeID, req.IdempotencyKey, req.Amount).Scan(&id)
	if err == nil {
		return Refund{Ref: refundRef(id)}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Refund{}, err
	}
	// Either the key was used before, or the charge can't be refunded.
	var same bool
	err = f.db.QueryRow(ctx, `
		SELECT id, charge_id = $2 AND amount = $3::numeric
		FROM fake_provider_refunds WHERE idempotency_key = $1`,
		req.IdempotencyKey, chargeID, req.Amount).Scan(&id, &same)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Refund{}, ErrNotRefundable
	case err != nil:
		return Refund{}, err
	case !same:
		return Refund{}, ErrIdempotencyMismatch
	}
	return Refund{Ref: refundRef(id)}, nil
}

func chargeRef(id int64) string { return fmt.Sprintf("ch_fake_%d", id) }
func refundRef(id int64) string { return fmt.Sprintf("re_fake_%d", id) }

func parseRef(ref, prefix string) (int64, bool) {
	rest, ok := strings.CutPrefix(ref, prefix)
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil && id > 0
}
