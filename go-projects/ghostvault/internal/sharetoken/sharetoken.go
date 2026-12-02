package sharetoken

import (
	"errors"
	"regexp"
	"strings"
)

const (
	MinLength = 3
	MaxLength = 48
)

var (
	ErrInvalidFormat = errors.New("share token must be 3-48 characters, letters, digits, and hyphens, starting and ending with alphanumeric")
	ErrReserved      = errors.New("share token is reserved")
)

var tokenPattern = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?$`)

var reserved = map[string]struct{}{
	"meta":    {},
	"unlock":  {},
	"files":   {},
	"api":     {},
	"admin":   {},
	"health":  {},
	"healthz": {},
	"readyz":  {},
	"notes":   {},
	"shares":  {},
}

// Normalize trims whitespace from a candidate share token.
func Normalize(raw string) string {
	return strings.TrimSpace(raw)
}

// IsReserved reports whether a token is blocked (case-insensitive).
func IsReserved(token string) bool {
	_, ok := reserved[strings.ToLower(token)]
	return ok
}

// Validate checks a normalized token against format and reserved rules.
func Validate(token string) error {
	if len(token) < MinLength || len(token) > MaxLength {
		return ErrInvalidFormat
	}
	if strings.Contains(token, "--") {
		return ErrInvalidFormat
	}
	if !tokenPattern.MatchString(token) {
		return ErrInvalidFormat
	}
	if IsReserved(token) {
		return ErrReserved
	}
	return nil
}

// AvailabilityReason returns invalid, reserved, or empty when the token is acceptable.
func AvailabilityReason(raw string) (token string, reason string) {
	token = Normalize(raw)
	if token == "" {
		return "", "invalid"
	}
	if err := Validate(token); err != nil {
		switch {
		case errors.Is(err, ErrReserved):
			return token, "reserved"
		default:
			return token, "invalid"
		}
	}
	return token, ""
}
