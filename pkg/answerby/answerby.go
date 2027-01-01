// Package answerby marks a context whose caller waits for the answer only until its deadline.
package answerby

import "context"

type key struct{}

// With says that somebody waits for the answer until ctx ends: what comes before a write keeps
// that deadline, and what follows a stored write does not hold the answer.
func With(ctx context.Context) context.Context { return context.WithValue(ctx, key{}, true) }

// Waits reports whether ctx came from With.
func Waits(ctx context.Context) bool {
	v, _ := ctx.Value(key{}).(bool)
	return v
}

// PastRequest is ctx for what follows a stored write: the end of the request does not stop it.
// A deadline of With stays, so no later step waits without limit.
func PastRequest(ctx context.Context) context.Context {
	if Waits(ctx) {
		return ctx
	}
	return context.WithoutCancel(ctx)
}
