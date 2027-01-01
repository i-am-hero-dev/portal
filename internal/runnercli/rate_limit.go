package runnercli

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// How long a refusal is waited out that names no time, and the longest wait for one that does.
const (
	refusedFor    = 5 * time.Second
	refusedForMax = 5 * time.Minute
)

// rateLimited reports that the hub refused a request only because there were too many, and
// after what time it may be sent again.
func rateLimited(err error) (wait time.Duration, is bool) {
	var he *HubError
	if !errors.As(err, &he) || he.Status != http.StatusTooManyRequests {
		return 0, false
	}
	secs, convErr := strconv.Atoi(he.RetryAfter)
	if convErr != nil || secs <= 0 {
		return refusedFor, true
	}
	return time.Duration(min(secs, int(refusedForMax/time.Second))) * time.Second, true
}

type waitKey struct{}

// waitRules say what may end a wait for a refusal, besides the context itself.
type waitRules struct {
	// beaten: a heartbeat watches the context and ends it with the lease.
	beaten bool
	// stop ends the wait when a person stops the session.
	stop <-chan struct{}
}

func waitsOf(ctx context.Context) waitRules {
	r, _ := ctx.Value(waitKey{}).(waitRules)
	return r
}

// beaten marks a context that a heartbeat ends: only there a refusal is waited out for long.
func beaten(ctx context.Context) context.Context {
	r := waitsOf(ctx)
	r.beaten = true
	return context.WithValue(ctx, waitKey{}, r)
}

// untilStop ends the waits for a refusal, not the requests, when stop closes.
func untilStop(ctx context.Context, stop <-chan struct{}) context.Context {
	r := waitsOf(ctx)
	r.stop = stop
	return context.WithValue(ctx, waitKey{}, r)
}

func halted(ctx context.Context) bool {
	select {
	case <-waitsOf(ctx).stop:
		return true
	default:
		return false
	}
}

// waitRefused waits before a refused request is sent again. false: give it up, because the
// context ended, a person stopped, or nobody watches and the waits passed refusedForMax.
func waitRefused(ctx context.Context, waited *time.Duration, wait time.Duration) bool {
	r := waitsOf(ctx)
	if *waited += wait; !r.beaten && *waited > refusedForMax {
		return false
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-r.stop:
	case <-t.C:
		return ctx.Err() == nil && !halted(ctx)
	}
	return false
}
