package agentmsg

import "context"

type settlesKey struct{}

// WithSettles marks the direct message that is stored with ctx as Message.Settles. It goes in
// the context like WithReplyID: the message is made and inserted in one step.
func WithSettles(ctx context.Context) context.Context {
	return context.WithValue(ctx, settlesKey{}, true)
}

// SettlesFrom reports whether WithSettles was called.
func SettlesFrom(ctx context.Context) bool {
	on, _ := ctx.Value(settlesKey{}).(bool)
	return on
}
