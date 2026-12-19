package httpapi

import (
	"errors"
	"net/http"

	"github.com/artaro/roomlock/api/internal/hotel"
)

// FieldError is the details object of a 400 or 409: which input was wrong
// and why. hotel and auth errors both map to it, so every endpoint shares
// one error envelope (spec 008, section 6.4).
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type errorBody struct {
	Error   string      `json:"error"`
	Details *FieldError `json:"details,omitempty"`
}

// writeError writes the API's one error shape: {"error": code} plus details
// for a validation error. Internal errors never carry details (spec 002).
func writeError(w http.ResponseWriter, status int, code string, details *FieldError) {
	writeJSON(w, status, errorBody{Error: code, Details: details})
}

// writeValidationError answers 400 for an error from a hotel.Parse* function.
func writeValidationError(w http.ResponseWriter, err error) {
	var details *FieldError
	if v := (*hotel.ValidationError)(nil); errors.As(err, &v) {
		details = &FieldError{Field: v.Field, Message: v.Message}
	}
	writeError(w, http.StatusBadRequest, "invalid_request", details)
}

// rejectRepeated answers 400 when any of names is sent more than once, which
// would otherwise silently use only its first value (spec 003 R12, 004 R12).
func rejectRepeated(w http.ResponseWriter, r *http.Request, names []string, hint string) bool {
	q := r.URL.Query()
	for _, name := range names {
		if len(q[name]) > 1 {
			writeError(w, http.StatusBadRequest, "invalid_request", &FieldError{Field: name, Message: "must be sent only once" + hint})
			return true
		}
	}
	return false
}
