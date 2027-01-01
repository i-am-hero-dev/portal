package runner

import "context"

type afterSilence struct{}

// AllowAfterSilence marks a start of a hosted review that the caller gave a reason for: the
// reviews of the commit that ended without a verdict do not stop it.
func AllowAfterSilence(ctx context.Context) context.Context {
	return context.WithValue(ctx, afterSilence{}, true)
}

// AllowedAfterSilence reports the mark of AllowAfterSilence.
func AllowedAfterSilence(ctx context.Context) bool {
	allowed, _ := ctx.Value(afterSilence{}).(bool)
	return allowed
}
