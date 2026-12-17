// Package payment is Roomlock's seam to a payment provider (spec 010). The
// only provider is Fake, a deterministic stand-in driven by test tokens.
package payment

import (
	"context"
	"errors"
)

// Provider charges and refunds. A nil error means the answer is definitive.
// Any error means the outcome is unknown: the caller must not assume the
// money moved or did not move, and retries later with the same key.
type Provider interface {
	Charge(ctx context.Context, req ChargeRequest) (Charge, error)
	Refund(ctx context.Context, req RefundRequest) (Refund, error)
}

// ChargeRequest asks for one charge. The provider charges at most once per
// IdempotencyKey, however often it is asked.
type ChargeRequest struct {
	IdempotencyKey string // "booking-" + bookings.payment_key
	PaymentMethod  string // "pm_card_ok"
	Amount         string // decimal text, "6732.00"; never a float
	Currency       string // "THB"
}

// ChargeStatus is a definitive answer to a charge.
type ChargeStatus string

const (
	ChargeSucceeded ChargeStatus = "succeeded"
	ChargeDeclined  ChargeStatus = "declined"
)

// Decline codes a provider may return.
const (
	DeclineCardDeclined         = "card_declined"
	DeclineInsufficientFunds    = "insufficient_funds"
	DeclineInvalidPaymentMethod = "invalid_payment_method"
)

// Charge is the provider's answer.
type Charge struct {
	Ref         string // "ch_fake_17"
	Status      ChargeStatus
	DeclineCode string // set only when declined
}

// RefundRequest asks to refund part or all of a succeeded charge, once per
// IdempotencyKey.
type RefundRequest struct {
	IdempotencyKey string // "refund-" + bookings.payment_key
	ChargeRef      string
	Amount         string
}

// Refund is the provider's answer to a refund.
type Refund struct {
	Ref string // "re_fake_3"
}

var (
	// ErrUnavailable: the provider did not process the request.
	ErrUnavailable = errors.New("payment provider unavailable")
	// ErrIdempotencyMismatch: the key was used before with a different request.
	ErrIdempotencyMismatch = errors.New("idempotency key reused with a different request")
	// ErrNotRefundable: the charge does not exist, did not succeed, or is
	// smaller than the refund.
	ErrNotRefundable = errors.New("charge cannot be refunded")
)
