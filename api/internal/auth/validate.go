package auth

import (
	"net/mail"
	"strings"
	"unicode/utf8"
)

// ValidationError is a rule an email or password broke. Its text is safe to
// show the user; it never contains the password.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func invalid(msg string) error { return &ValidationError{Message: msg} }

// NormalizeAndValidateEmail trims ASCII whitespace, lowercases, and checks
// the result (R4 step 3). Only " \t\r\n" are trimmed: strings.TrimSpace would
// also strip Unicode spaces such as U+00A0, which must fail instead.
func NormalizeAndValidateEmail(raw string) (string, error) {
	email := strings.ToLower(strings.Trim(raw, " \t\r\n"))
	if len(email) < 5 || len(email) > 254 {
		return "", invalid("must be between 5 and 254 bytes")
	}
	for i := 0; i < len(email); i++ {
		if c := email[i]; c <= ' ' || c > '~' {
			return "", invalid("must be printable ASCII with no spaces")
		}
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || strings.Contains(domain, "@") {
		return "", invalid("must contain exactly one @")
	}
	if len(local) < 1 || len(local) > 64 {
		return "", invalid("the part before @ must be 1 to 64 bytes")
	}
	if !strings.Contains(domain, ".") {
		return "", invalid("the domain must contain a dot")
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" {
			return "", invalid("the domain must not have empty labels")
		}
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return "", invalid("must be a plain email address")
	}
	return email, nil
}

// ValidateSignupPassword checks a new password (R4 step 4, signup). It is
// never trimmed.
func ValidateSignupPassword(raw string) error {
	if err := validatePassword(raw); err != nil {
		return err
	}
	if utf8.RuneCountInString(raw) < 12 {
		return invalid("must be at least 12 characters")
	}
	return nil
}

// ValidateLoginPassword checks a login password (R4 step 4, login). It skips
// the 12-character minimum, so raising it later never locks anyone out.
func ValidateLoginPassword(raw string) error { return validatePassword(raw) }

func validatePassword(raw string) error {
	switch {
	case !utf8.ValidString(raw):
		return invalid("must be valid UTF-8")
	case strings.IndexByte(raw, 0) >= 0:
		return invalid("must not contain a NUL character")
	case raw == "":
		return invalid("is required")
	case len(raw) > 128:
		return invalid("must be at most 128 bytes")
	}
	return nil
}
