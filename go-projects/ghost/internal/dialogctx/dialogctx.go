package dialogctx

import "context"

type ctxKey struct{}

// With attaches the active dialog_id to ctx for the current agent activation.
func With(ctx context.Context, dialogID string) context.Context {
	if dialogID == "" {
		return ctx
	}
	return context.WithValue(ctx, ctxKey{}, dialogID)
}

// From returns the active dialog_id from ctx, or "" if absent.
func From(ctx context.Context) string {
	id, _ := ctx.Value(ctxKey{}).(string)
	return id
}
