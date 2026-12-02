package sharecode

import (
	"crypto/rand"
	"errors"
	"math/big"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
const codeLength = 6

const (
	MinLength = 4
	MaxLength = 16
)

var ErrInvalidFormat = errors.New("access code must be 4-16 characters from 23456789ABCDEFGHJKLMNPQRSTUVWXYZ")

// Generate returns a random access code and its bcrypt hash.
func Generate() (plain string, hash string, err error) {
	var b strings.Builder
	for i := 0; i < codeLength; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", "", err
		}
		b.WriteByte(alphabet[n.Int64()])
	}
	plain = b.String()
	sum, err := bcrypt.GenerateFromPassword([]byte(normalize(plain)), bcrypt.DefaultCost)
	if err != nil {
		return "", "", err
	}
	return plain, string(sum), nil
}

// Validate checks a normalized or raw access code against format rules.
func Validate(plain string) error {
	plain = normalize(plain)
	if len(plain) < MinLength || len(plain) > MaxLength {
		return ErrInvalidFormat
	}
	for i := 0; i < len(plain); i++ {
		if !strings.ContainsRune(alphabet, rune(plain[i])) {
			return ErrInvalidFormat
		}
	}
	return nil
}

// FromPlain validates and returns the normalized code with its bcrypt hash.
func FromPlain(plain string) (normalized string, hash string, err error) {
	plain = normalize(plain)
	if err := Validate(plain); err != nil {
		return "", "", err
	}
	sum, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", "", err
	}
	return plain, string(sum), nil
}

func normalize(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// Verify compares a plaintext code against a bcrypt hash (case-insensitive).
func Verify(plain, hash string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(normalize(plain))) == nil
}
