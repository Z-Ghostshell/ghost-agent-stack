package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type Resolver struct {
	Store    *store.Store
	AdminKey string
}

func (r *Resolver) Resolve(ctx context.Context, header string) (*Principal, error) {
	if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
		return nil, ErrMissing
	}
	token := strings.TrimSpace(header[len("Bearer "):])
	if token == "" {
		return nil, ErrMissing
	}
	if r.AdminKey != "" && ConstantTimeEqual([]byte(token), []byte(r.AdminKey)) {
		return &Principal{IsRoot: true}, nil
	}
	prefix, secret, err := ParseKey(token)
	if err != nil {
		return nil, ErrInvalid
	}
	key, err := r.Store.GetAPIKeyByPrefix(ctx, prefix)
	if err != nil {
		return nil, ErrInvalid
	}
	if !ConstantTimeEqual(key.KeyHash, HashSecret(secret)) {
		return nil, ErrInvalid
	}
	caps, err := r.Store.GetGrants(ctx, key.TenantID, key.UserID)
	if err != nil {
		return nil, err
	}
	user, err := r.Store.GetUser(ctx, key.TenantID, key.UserID)
	if err != nil {
		return nil, err
	}
	r.Store.TouchAPIKey(ctx, key.ID)
	p := &Principal{
		TenantID: key.TenantID,
		UserID:   key.UserID,
		Handle:   user.Handle,
		Caps:     map[Capability]bool{},
	}
	for _, c := range caps {
		p.Caps[Capability(c)] = true
	}
	return p, nil
}

var (
	ErrMissing = httpAuthErr{Code: http.StatusUnauthorized, Msg: "missing bearer token"}
	ErrInvalid = httpAuthErr{Code: http.StatusUnauthorized, Msg: "invalid bearer token"}
)

type httpAuthErr struct {
	Code int
	Msg  string
}

func (e httpAuthErr) Error() string { return e.Msg }
