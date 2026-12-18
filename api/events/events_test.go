package events

import (
	"encoding/json"
	"strings"
	"testing"
)

func valid() map[string]any {
	return map[string]any{
		"eventId": "8f0d6c5e-2a7b-4c1e-9d43-0b6f5a1c2e77", "type": TypeCancelled, "version": 1,
		"occurredAt": "2026-12-18T10:48:21Z", "bookingId": 3, "userId": 2, "hotelId": 17,
		"hotelName": "Skyline Bangkok Boutique Hotel", "roomTypeId": 49, "roomTypeName": "Deluxe King",
		"checkIn": "2026-12-28", "checkOut": "2026-12-30", "nights": 2, "guests": 1,
		"totalPrice": "4284.00", "currency": "THB", "freeCancellation": true, "refundAmount": "4284.00",
	}
}

func encode(t *testing.T, m map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Spec 012 R3: the schema accepts section 6.3's message and refuses what
// its table rules out, with format assertion on and 64-bit IDs intact.
func TestSchema_R3_AcceptsSpecMessageRefusesOthers(t *testing.T) {
	if err := Validate(encode(t, valid())); err != nil {
		t.Fatalf("section 6.3 example refused: %v", err)
	}
	confirmed := valid()
	confirmed["type"], confirmed["refundAmount"] = TypeConfirmed, nil
	if err := Validate(encode(t, confirmed)); err != nil {
		t.Errorf("confirmed with null refund refused: %v", err)
	}
	noRefund := valid()
	noRefund["refundAmount"] = nil
	if err := Validate(encode(t, noRefund)); err != nil {
		t.Errorf("cancelled with null refund refused: %v", err)
	}
	// 2^63-1 must survive decoding: a float64 would round it to 2^63.
	maxID := strings.Replace(string(encode(t, valid())), `"bookingId":3`, `"bookingId":9223372036854775807`, 1)
	if err := Validate([]byte(maxID)); err != nil {
		t.Errorf("bookingId 2^63-1 refused: %v", err)
	}
	overID := strings.Replace(string(encode(t, valid())), `"bookingId":3`, `"bookingId":9223372036854775808`, 1)
	if err := Validate([]byte(overID)); err == nil {
		t.Error("bookingId 2^63 accepted")
	}

	for name, change := range map[string]func(m map[string]any){
		"unknown property":           func(m map[string]any) { m["email"] = "a@b.c" },
		"missing refundAmount":       func(m map[string]any) { delete(m, "refundAmount") },
		"version 2":                  func(m map[string]any) { m["version"] = 2 },
		"unknown type":               func(m map[string]any) { m["type"] = "booking.failed" },
		"eventId not a UUID":         func(m map[string]any) { m["eventId"] = "not-a-uuid" },
		"impossible checkIn":         func(m map[string]any) { m["checkIn"] = "2026-02-30" },
		"impossible occurredAt":      func(m map[string]any) { m["occurredAt"] = "2026-02-30T00:00:00Z" },
		"occurredAt with offset":     func(m map[string]any) { m["occurredAt"] = "2026-12-18T10:48:21+07:00" },
		"refund on confirmed":        func(m map[string]any) { m["type"] = TypeConfirmed },
		"price as number":            func(m map[string]any) { m["totalPrice"] = 4284 },
		"price too big for column":   func(m map[string]any) { m["totalPrice"] = "1234567890123.00" },
		"price with one decimal":     func(m map[string]any) { m["totalPrice"] = "4284.0" },
		"zero id":                    func(m map[string]any) { m["hotelId"] = 0 },
		"31 nights":                  func(m map[string]any) { m["nights"] = 31 },
		"empty hotel name":           func(m map[string]any) { m["hotelName"] = "" },
		"other currency":             func(m map[string]any) { m["currency"] = "USD" },
		"freeCancellation as string": func(m map[string]any) { m["freeCancellation"] = "true" },
	} {
		m := valid()
		change(m)
		if err := Validate(encode(t, m)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, raw := range []string{``, `null`, `[]`, `"x"`, `{"eventId":`} {
		if err := Validate([]byte(raw)); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}
