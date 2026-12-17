package booking

import "github.com/artaro/roomlock/api/internal/hotel"

// ValidationError names the first invalid field, as elsewhere in the API.
type ValidationError = hotel.ValidationError

// ValidateBookInput checks R2 steps (4) and (5) in order. Nil pointers are
// missing or JSON null fields. UserID and IdempotencyKey are left for the
// caller.
func ValidateBookInput(holdID *int64, paymentMethod *string) (BookInput, error) {
	if holdID == nil || *holdID < 1 {
		return BookInput{}, &ValidationError{Field: "holdId", Message: "must be a positive whole number, like 42"}
	}
	if paymentMethod == nil || !validPaymentMethod(*paymentMethod) {
		return BookInput{}, &ValidationError{Field: "paymentMethod", Message: "must look like pm_card_ok: pm_ then 1 to 64 of a-z, 0-9 or '_'"}
	}
	return BookInput{HoldID: *holdID, PaymentMethod: *paymentMethod}, nil
}

// validPaymentMethod is ^pm_[a-z0-9_]{1,64}$, the same rule as the
// bookings.payment_method CHECK.
func validPaymentMethod(s string) bool {
	if len(s) < 4 || len(s) > 67 || s[:3] != "pm_" {
		return false
	}
	for i := 3; i < len(s); i++ {
		if !paymentMethodChar(s[i]) {
			return false
		}
	}
	return true
}

func paymentMethodChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'
}
