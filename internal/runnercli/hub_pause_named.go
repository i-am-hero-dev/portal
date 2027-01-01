package runnercli

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"
)

// namedMost keeps a header of any size from overflowing a time.
const namedMost = 24 * time.Hour

// namedFor is the time that a Retry-After header names, not cut to the longest pause; 0: none.
func namedFor(retryAfter string) time.Duration {
	secs, err := strconv.Atoi(retryAfter)
	if err != nil || secs <= 0 {
		return 0
	}
	return time.Duration(min(secs, int(namedMost/time.Second))) * time.Second
}

// secondsLeft is the header value for a wait; at least 1, as no number means "not named".
func secondsLeft(wait time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(wait.Seconds()))))
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// leftOf makes the error of a Git call name only what is left of its rate limit: the time
// until the later of its own reopening and the one named last to any request. A call whose
// time ran out before its next send was refused only if a limit held it; own says so.
func (p *hubPause) leftOf(path string, own time.Time, err error) error {
	p.mu.Lock()
	shared := p.named[bucketAPI]
	p.mu.Unlock()
	now := p.now()
	var answer *HubError
	if errors.As(err, &answer) {
		reopens := later(answer.reopens, shared)
		if answer.Status == http.StatusTooManyRequests && (!answer.reopens.IsZero() || reopens.After(now)) {
			answer.RetryAfter = secondsLeft(reopens.Sub(now))
		}
		return err
	}
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, errNotSent) {
		return err // a timeout of anything else keeps its own cause
	}
	var held *heldError
	if errors.As(err, &held) {
		own = later(own, held.reopens)
	}
	if own.IsZero() {
		return err
	}
	return refusal(path, later(own, shared).Sub(now))
}
