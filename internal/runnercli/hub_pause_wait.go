package runnercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// sendRoom is what a context must leave after a wait for a request that names no time.
const sendRoom = 2 * time.Second

type tryKey struct{}

// attempt is the time of one request and what a deadline must still leave after a wait.
type attempt struct{ most, room time.Duration }

// tryFor gives each request of the context its own time, counted from when it may be sent:
// a wait for a rate limit is not taken from it.
func tryFor(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, tryKey{}, attempt{d, d})
}

// tryUpTo is tryFor for a request whose caller may give it less than d altogether.
func tryUpTo(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, tryKey{}, attempt{d, sendRoom})
}

// errNotSent says that a request's context ended while it waited: the hub never had it.
var errNotSent = errors.New("not sent")

// heldError says that the context ended while the request waited out a rate limit.
type heldError struct {
	reopens time.Time // when the rate limit lets the request be sent
	cause   error
}

func (e *heldError) Error() string   { return fmt.Sprintf("%v: %v", errNotSent, e.cause) }
func (e *heldError) Unwrap() []error { return []error{errNotSent, e.cause} }

// admit waits until the request may be sent and returns the context to send it on.
func (p *hubPause) admit(ctx context.Context, path string, poll bool) (context.Context, context.CancelFunc, error) {
	try, _ := ctx.Value(tryKey{}).(attempt)
	if err := p.await(ctx, path, poll, cmp.Or(try.room, sendRoom)); err != nil {
		return ctx, nil, err
	}
	// A dead context sends nothing: the caller keeps what it has.
	if err := ctx.Err(); err != nil {
		return ctx, nil, fmt.Errorf("%w: %w", errNotSent, err)
	}
	if try.most > 0 {
		out, cancel := context.WithTimeout(ctx, try.most)
		return out, cancel, nil
	}
	return ctx, func() {}, nil
}

// isPoll says that the operation only asks, and will ask again: it lets a Git call go first.
// A path says too little, as a command and an approval are read and settled under one.
func isPoll(path string, body any) bool {
	switch q := body.(type) {
	case *proto.ApprovalExchange:
		return q.Op == proto.ApprovalSync
	case *proto.CommandRequest:
		return q.Op == proto.CommandNext || q.Op == proto.CommandPending
	}
	return path == proto.PathLease || path == proto.PathTestLease || path == proto.PathResolutionLease
}

// await waits until the request may be sent: a runner that asks on stays over the limit. A
// poll is refused here at once, as the hub would: it asks again, and its loop must not stand.
// So is what would not be sent before its context or a Stop ends.
func (p *hubPause) await(ctx context.Context, path string, poll bool, room time.Duration) error {
	b, counted := bucketOf(path)
	if !counted {
		return nil
	}
	for wait := p.closedFor(b, poll); wait > 0; wait = p.closedFor(b, poll) {
		// The doctor asks for repo access between two hellos: it must not wait there.
		if end, ok := ctx.Deadline(); poll || path == proto.PathRepoAccess || ok && end.Sub(utc.Now()) <= wait+room {
			return refusal(path, wait)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return &heldError{utc.Now().Add(wait), ctx.Err()}
		case <-waitsOf(ctx).stop:
			t.Stop()
			return refusal(path, wait)
		case <-t.C:
		}
	}
	return nil
}

// refusal is the hub's "Too many requests", for a request that was not sent.
func refusal(path string, wait time.Duration) error {
	secs := secondsLeft(wait)
	return &HubError{Path: path, Status: http.StatusTooManyRequests, RetryAfter: secs,
		Message: fmt.Sprintf(`{"error":{"message":"Too many requests, try again in %s s (not sent)"}}`, secs)}
}
