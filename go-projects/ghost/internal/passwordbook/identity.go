package passwordbook

import "context"

// Identity comes only from a verified human request, never from tool parameters.
// An unlock in one authenticated session does not unlock another session's book.
type Identity struct {
	PrincipalID string
	SessionID   string
}

type identityContextKey struct{}

func WithIdentity(ctx context.Context, identity Identity) context.Context {
	return context.WithValue(ctx, identityContextKey{}, identity)
}

func IdentityFromContext(ctx context.Context) (Identity, bool) {
	identity, ok := ctx.Value(identityContextKey{}).(Identity)
	return identity, ok && identity.PrincipalID != "" && identity.SessionID != ""
}
