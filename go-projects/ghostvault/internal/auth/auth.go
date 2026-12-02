package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/google/uuid"
)

const (
	KeyScheme       = "gvk"
	prefixBytes     = 6
	secretBytes     = 24
	prefixCharCount = 12
)

type Capability string

const (
	CapRead  Capability = "read"
	CapWrite Capability = "write"
	CapAdmin Capability = "admin"
)

type Principal struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Handle   string
	Caps     map[Capability]bool
	IsRoot   bool
}

func (p *Principal) Has(c Capability) bool {
	if p == nil {
		return false
	}
	if p.IsRoot {
		return true
	}
	if p.Caps[CapAdmin] {
		return true
	}
	return p.Caps[c]
}

type contextKey int

const principalKey contextKey = 1

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey, p)
}

func PrincipalFrom(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(principalKey).(*Principal)
	return p, ok
}

// MintKey returns (full token, prefix, sha256 hash of secret).
// Token format: gvk_<prefix12>_<secret>.
func MintKey() (token string, prefix string, hash []byte, err error) {
	pb := make([]byte, prefixBytes)
	if _, err := rand.Read(pb); err != nil {
		return "", "", nil, err
	}
	sb := make([]byte, secretBytes)
	if _, err := rand.Read(sb); err != nil {
		return "", "", nil, err
	}
	prefix = hex.EncodeToString(pb)
	secretStr := hex.EncodeToString(sb)
	token = KeyScheme + "_" + prefix + "_" + secretStr
	sum := sha256.Sum256([]byte(secretStr))
	return token, prefix, sum[:], nil
}

func ParseKey(token string) (prefix string, secret string, err error) {
	parts := strings.SplitN(strings.TrimSpace(token), "_", 3)
	if len(parts) != 3 || parts[0] != KeyScheme {
		return "", "", errors.New("malformed key")
	}
	if len(parts[1]) != prefixCharCount || parts[2] == "" {
		return "", "", errors.New("malformed key")
	}
	return parts[1], parts[2], nil
}

func HashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func ConstantTimeEqual(a, b []byte) bool {
	return subtle.ConstantTimeCompare(a, b) == 1
}
