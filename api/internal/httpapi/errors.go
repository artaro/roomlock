package httpapi

import (
	"net/http"

	"github.com/artaro/roomlock/api/internal/hotel"
)

type errorBody struct {
	Error   string                 `json:"error"`
	Details *hotel.ValidationError `json:"details,omitempty"`
}

// writeError writes the API's one error shape: {"error": code} plus details
// for a validation error. Internal errors never carry details (spec 002).
func writeError(w http.ResponseWriter, status int, code string, details *hotel.ValidationError) {
	writeJSON(w, status, errorBody{Error: code, Details: details})
}

// writeValidationError answers 400 for an error from a hotel.Parse* function.
func writeValidationError(w http.ResponseWriter, err error) {
	v, _ := err.(*hotel.ValidationError)
	writeError(w, http.StatusBadRequest, "invalid_request", v)
}

// rejectRepeated answers 400 when any of names is sent more than once, which
// would otherwise silently use only its first value (spec 003 R12, 004 R12).
func rejectRepeated(w http.ResponseWriter, r *http.Request, names []string, hint string) bool {
	q := r.URL.Query()
	for _, name := range names {
		if len(q[name]) > 1 {
			writeError(w, http.StatusBadRequest, "invalid_request", &hotel.ValidationError{Field: name, Message: "must be sent only once" + hint})
			return true
		}
	}
	return false
}
