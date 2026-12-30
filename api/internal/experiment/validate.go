package experiment

import (
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/artaro/roomlock/api/internal/hotel"
)

// ValidationError names the first invalid field, as elsewhere in the API.
type ValidationError = hotel.ValidationError

// VisitorIDHeader carries the visitor's ID.
const VisitorIDHeader = "X-Visitor-Id"

// simulatedPrefix marks the keys of simulated experiments (R17).
const simulatedPrefix = "sim-"

var (
	visitorID     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	experimentKey = regexp.MustCompile(`^[a-z][a-z0-9-]{2,49}$`) // the same rule as the table's CHECK
)

// ParseVisitorID returns the one visitor ID among the header's values: a
// lowercase version 4 UUID. The error never repeats what was sent (R18).
func ParseVisitorID(values []string) (string, error) {
	if len(values) != 1 || !visitorID.MatchString(values[0]) {
		return "", &ValidationError{Field: VisitorIDHeader, Message: "send exactly one X-Visitor-Id header with a lowercase version 4 UUID"}
	}
	return values[0], nil
}

// ValidateKey checks an experiment key's format.
func ValidateKey(key string) error {
	if !experimentKey.MatchString(key) {
		return &ValidationError{Field: "key", Message: "must be 3 to 50 of a-z, 0-9 or '-', starting with a letter"}
	}
	return nil
}

// CreateInput is what an admin chooses for a new experiment.
type CreateInput struct {
	Key, Description                                string
	TreatmentPercent, BaselineBps, MinimumEffectBps int
}

// ValidateCreate checks the fields in section 6.3's order. A nil pointer is a
// missing field or JSON null. The numbers are floats so that 10.5 or 1e30
// fails on its own field instead of failing to decode.
func ValidateCreate(key, description *string, treatmentPercent, baselineBps, minimumEffectBps *float64) (CreateInput, error) {
	var in CreateInput
	if key == nil {
		return in, ValidateKey("")
	}
	if err := ValidateKey(*key); err != nil {
		return in, err
	}
	if strings.HasPrefix(*key, simulatedPrefix) {
		return in, &ValidationError{Field: "key", Message: "must not start with sim-, which marks simulated experiments"}
	}
	in.Key = *key

	if description != nil {
		in.Description = strings.TrimSpace(*description)
	}
	if n := utf8.RuneCountInString(in.Description); n < 1 || n > 200 || strings.ContainsFunc(in.Description, unicode.IsControl) {
		return in, &ValidationError{Field: "description", Message: "must be 1 to 200 characters, without control characters"}
	}

	for _, f := range []struct {
		field    string
		value    *float64
		min, max float64
		message  string
		dst      *int
	}{
		{"treatmentPercent", treatmentPercent, 10, 90, "must be a whole number from 10 to 90", &in.TreatmentPercent},
		{"baselineBps", baselineBps, 10, 9000, "must be a whole number from 10 to 9000", &in.BaselineBps},
		{"minimumEffectBps", minimumEffectBps, 10, 5000, "must be a whole number from 10 to 5000", &in.MinimumEffectBps},
	} {
		if f.value == nil || *f.value < f.min || *f.value > f.max || *f.value != math.Trunc(*f.value) {
			return in, &ValidationError{Field: f.field, Message: f.message}
		}
		*f.dst = int(*f.value)
	}
	if in.BaselineBps+in.MinimumEffectBps > 9900 {
		return in, &ValidationError{Field: "minimumEffectBps", Message: "must be at most 9900 together with baselineBps"}
	}
	return in, nil
}
