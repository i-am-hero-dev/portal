package faults

import (
	"context"
	"sync/atomic"
	"testing"
)

// CancelAfter returns a context that ends at the nth call of step, counted from 1.
// Call step where the thing that is stopped should have got to: in a fake, or with
// Transport.After or Mongo.After, which fail the test when that call never came. A step
// that you call yourself is not missed: a table may make the context for every case.
func CancelAfter(t testing.TB, parent context.Context, n int) (ctx context.Context, step func()) {
	t.Helper()
	counted(t, n)
	ctx, cancel := context.WithCancel(parent)
	t.Cleanup(cancel)
	var steps atomic.Int64
	return ctx, func() {
		if steps.Add(1) == int64(n) {
			cancel()
		}
	}
}
