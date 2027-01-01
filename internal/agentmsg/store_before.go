package agentmsg

import (
	"context"
	"time"

	"iamhero.dev/pkg/errx"
)

// ErrSendTooLate: the sender woke up after the time its message could be stored in.
var ErrSendTooLate = errx.Conflict("the message was not sent: its assignment was made too long ago")

type storeBeforeKey struct{}

// WithStoreBefore keeps the message that is stored with ctx out of the database from at on. A
// given up message id is barred by a record that is removed one day, so a late send must stop.
func WithStoreBefore(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, storeBeforeKey{}, at)
}

// StoreBeforeFrom is the time of WithStoreBefore, if it was called.
func StoreBeforeFrom(ctx context.Context) (time.Time, bool) {
	at, ok := ctx.Value(storeBeforeKey{}).(time.Time)
	return at, ok
}
