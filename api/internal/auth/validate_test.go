package auth

import (
	"strings"
	"testing"
)

// Spec 008 R4 step 3: email normalization and rules.
func TestValidate_R4_Email(t *testing.T) {
	ok := map[string]string{
		"  Art@Example.COM  ":                    "art@example.com",
		"\tart@example.com\r\n":                  "art@example.com",
		"a@b.c":                                  "a@b.c", // 5 bytes, the minimum
		"first.last+tag@sub.ex.co":               "first.last+tag@sub.ex.co",
		strings.Repeat("a", 64) + "@example.com": strings.Repeat("a", 64) + "@example.com",
		"a@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 63) + "." + strings.Repeat("e", 60): "a@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 63) + "." + strings.Repeat("e", 60), // 254 bytes
	}
	for in, want := range ok {
		got, err := NormalizeAndValidateEmail(in)
		if err != nil || got != want {
			t.Errorf("NormalizeAndValidateEmail(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"",
		"   ",
		"a@b.",                                   // 4 bytes and trailing dot
		"ab@c",                                   // no dot in domain
		" art@example.com",                       // NBSP is not trimmed
		"art@exa mple.com",                       // inner space
		"art@exämple.com",                        // non-ASCII
		"art\x00@example.com",                    // control byte
		"art@@example.com",                       // two @
		"art@ex@ample.com",                       // two @
		"artexample.com",                         // no @
		"@example.com",                           // empty local part
		strings.Repeat("a", 65) + "@example.com", // local part 65 bytes
		"art@.example.com",                       // leading dot
		"art@example.com.",                       // trailing dot
		"art@example..com",                       // empty label
		"\"a b\"@example.com",                    // quoted local part with space
		"Art <art@example.com>",                  // display name
		".art@example.com",                       // ParseAddress rejects a leading dot in the local part
		"a@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 63) + "." + strings.Repeat("e", 61), // 255 bytes
	}
	for _, in := range bad {
		if got, err := NormalizeAndValidateEmail(in); err == nil {
			t.Errorf("NormalizeAndValidateEmail(%q) = %q, want an error", in, got)
		}
	}
}

// Spec 008 R4 step 4: password rules for signup and login.
func TestValidate_R4_Password(t *testing.T) {
	emoji := "\U0001F600" // 4 bytes, 1 rune
	cases := []struct {
		name          string
		pw            string
		signup, login bool // valid?
	}{
		{"12 ASCII", "123456789012", true, true},
		{"11 ASCII", "12345678901", false, true},
		{"leading spaces kept", "   123456789", true, true},
		{"12 emoji (48 bytes)", strings.Repeat(emoji, 12), true, true},
		{"32 emoji (128 bytes)", strings.Repeat(emoji, 32), true, true},
		{"33 emoji (132 bytes)", strings.Repeat(emoji, 33), false, false},
		{"128 bytes", strings.Repeat("a", 128), true, true},
		{"129 bytes", strings.Repeat("a", 129), false, false},
		{"empty", "", false, false},
		{"NUL byte", "12345678901\x002", false, false},
		{"invalid UTF-8", "12345678901\xff", false, false},
		{"one char", "x", false, true},
	}
	for _, c := range cases {
		if err := ValidateSignupPassword(c.pw); (err == nil) != c.signup {
			t.Errorf("%s: ValidateSignupPassword err = %v, want valid=%v", c.name, err, c.signup)
		}
		if err := ValidateLoginPassword(c.pw); (err == nil) != c.login {
			t.Errorf("%s: ValidateLoginPassword err = %v, want valid=%v", c.name, err, c.login)
		}
	}
	// The message never echoes the password.
	if err := ValidateSignupPassword("short-secret"[:5]); err == nil || strings.Contains(err.Error(), "short") {
		t.Errorf("error %v must not contain the password", err)
	}
}
