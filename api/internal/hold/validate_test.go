package hold

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func fieldOf(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	var v *ValidationError
	if !errors.As(err, &v) {
		t.Fatalf("err = %v, want *ValidationError", err)
	}
	return v.Field
}

// Spec 009 R2: the Idempotency-Key rules (step 1) and steps (4) to (8) in order.
func TestHoldValidation_R2_Validators(t *testing.T) {
	t.Run("idempotency key", func(t *testing.T) {
		valid := strings.Repeat("aZ09._:-", 16) // 128 bytes
		for _, k := range []string{"a", "Key-1", "key-1", valid, "2b1f6c1e-8a3e-4c5d-9f00-1234567890ab"} {
			if err := ValidateIdempotencyKey(k); err != nil {
				t.Errorf("ValidateIdempotencyKey(%q) = %v, want nil", k, err)
			}
		}
		for _, k := range []string{"", "   ", " key-1", "key-1 ", "key with space", "kéy", "key/1", valid + "a"} {
			if got := fieldOf(t, ValidateIdempotencyKey(k)); got != "Idempotency-Key" {
				t.Errorf("ValidateIdempotencyKey(%q) field = %q, want Idempotency-Key", k, got)
			}
		}
	})

	today := time.Date(2027, 1, 10, 15, 30, 0, 0, time.UTC) // afternoon: only the UTC date counts
	ok := func() (*int64, *string, *string, *int) {
		return ptr(int64(7)), ptr("2027-01-10"), ptr("2027-01-13"), ptr(2)
	}
	cases := []struct {
		name   string
		mutate func(r **int64, in, out **string, g **int)
		field  string
	}{
		{"valid, checkIn today", func(**int64, **string, **string, **int) {}, ""},
		{"30 nights", func(_ **int64, _, out **string, _ **int) { *out = ptr("2027-02-09") }, ""},
		{"guests 1", func(_ **int64, _, _ **string, g **int) { *g = ptr(1) }, ""},
		{"guests 10", func(_ **int64, _, _ **string, g **int) { *g = ptr(10) }, ""},
		{"roomTypeId missing", func(r **int64, _, _ **string, _ **int) { *r = nil }, "roomTypeId"},
		{"roomTypeId 0", func(r **int64, _, _ **string, _ **int) { *r = ptr(int64(0)) }, "roomTypeId"},
		{"roomTypeId negative", func(r **int64, _, _ **string, _ **int) { *r = ptr(int64(-1)) }, "roomTypeId"},
		{"roomTypeId before everything", func(r **int64, in, out **string, g **int) {
			*r, *in, *out, *g = nil, nil, nil, nil
		}, "roomTypeId"},
		{"checkIn missing", func(_ **int64, in, _ **string, _ **int) { *in = nil }, "checkIn"},
		{"checkIn empty", func(_ **int64, in, _ **string, _ **int) { *in = ptr("") }, "checkIn"},
		{"checkIn impossible", func(_ **int64, in, _ **string, _ **int) { *in = ptr("2027-02-30") }, "checkIn"},
		{"checkIn padded", func(_ **int64, in, _ **string, _ **int) { *in = ptr(" 2027-01-10") }, "checkIn"},
		{"checkIn format before missing checkOut", func(_ **int64, in, out **string, _ **int) {
			*in, *out = ptr("2027-1-10"), nil
		}, "checkIn"},
		{"checkOut missing", func(_ **int64, _, out **string, _ **int) { *out = nil }, "checkOut"},
		{"checkOut malformed", func(_ **int64, _, out **string, _ **int) { *out = ptr("13/01/2027") }, "checkOut"},
		{"checkOut format before past checkIn", func(_ **int64, in, out **string, _ **int) {
			*in, *out = ptr("2027-01-09"), ptr("x")
		}, "checkOut"},
		{"checkIn yesterday", func(_ **int64, in, _ **string, _ **int) { *in = ptr("2027-01-09") }, "checkIn"},
		{"checkOut == checkIn", func(_ **int64, _, out **string, _ **int) { *out = ptr("2027-01-10") }, "checkOut"},
		{"31 nights", func(_ **int64, _, out **string, _ **int) { *out = ptr("2027-02-10") }, "checkOut"},
		{"stay before guests", func(_ **int64, in, _ **string, g **int) { *in, *g = ptr("2027-01-09"), ptr(0) }, "checkIn"},
		{"guests missing", func(_ **int64, _, _ **string, g **int) { *g = nil }, "guests"},
		{"guests 0", func(_ **int64, _, _ **string, g **int) { *g = ptr(0) }, "guests"},
		{"guests 11", func(_ **int64, _, _ **string, g **int) { *g = ptr(11) }, "guests"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, in, out, g := ok()
			tc.mutate(&r, &in, &out, &g)
			got, err := ValidateCreateInput(r, in, out, g, today)
			if f := fieldOf(t, err); f != tc.field {
				t.Fatalf("field = %q, want %q (err %v)", f, tc.field, err)
			}
			if tc.field == "" && (got.RoomTypeID != *r || got.Guests != *g || got.CheckIn.Format("2006-01-02") != *in || got.CheckOut.Format("2006-01-02") != *out) {
				t.Errorf("ValidateCreateInput = %+v, want the request's values", got)
			}
		})
	}
}

// Spec 009 R5/R9: an active hold is reported expired from expires_at on.
func TestEffectiveStatus_R9_Boundary(t *testing.T) {
	exp := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		status Status
		now    time.Time
		want   Status
	}{
		{StatusActive, exp.Add(-time.Second), StatusActive},
		{StatusActive, exp, StatusExpired},
		{StatusActive, exp.Add(time.Second), StatusExpired},
		{StatusExpired, exp.Add(-time.Hour), StatusExpired},
	} {
		if got := EffectiveStatus(tc.status, exp, tc.now); got != tc.want {
			t.Errorf("EffectiveStatus(%s, now=%v) = %s, want %s", tc.status, tc.now, got, tc.want)
		}
	}
}
