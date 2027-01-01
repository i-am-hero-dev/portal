package runnercli

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const (
	// pauseMost bounds the wait for a time that the hub names.
	pauseMost = 5 * time.Minute
	// pauseJitter spreads the runners that one refusal stopped at the same moment.
	pauseJitter = time.Second
	// pollQuiet keeps the polls back after a refusal, however short, so that the Git token of a
	// review that starts then is asked for first.
	pollQuiet = 10 * time.Second
)

// bucket is what the hub counts apart from the rest, or may refuse alone.
type bucket int

const (
	bucketAPI bucket = iota
	bucketBeat
	bucketPair
	buckets
)

// bucketOf says which bucket a path of the hub counts in; false: no runner limit.
func bucketOf(path string) (bucket, bool) {
	if strings.Contains(path, proto.PathPair) {
		return bucketPair, true
	}
	at := strings.Index(path, proto.APIPrefix)
	if at < 0 {
		return 0, false
	}
	path = path[at:]
	switch {
	case path == proto.PathHello || strings.HasPrefix(path, proto.APIPrefix+"runs/") && strings.HasSuffix(path, "/report"):
		return bucketBeat, true
	}
	return bucketAPI, true
}

// hubPause is the transport of a Client and keeps the times that the hub names after a "Too
// many requests". The Client waits for them before it sends, see await.
type hubPause struct {
	base http.RoundTripper
	now  func() time.Time

	mu    sync.Mutex
	until [buckets]time.Time
	quiet time.Time // no poll goes out before it
	// named is the latest time that a refusal named, uncapped; see leftOf.
	named [buckets]time.Time
	// first counts the Git calls that wait or are on the way: the polls let them go first.
	first int
}

func newHubPause() *hubPause { return &hubPause{base: http.DefaultTransport, now: utc.Now} }

// RoundTrip sends the request and notes the time of a refusal.
func (p *hubPause) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := p.base.RoundTrip(req)
	if b, counted := bucketOf(req.URL.Path); counted && err == nil && resp.StatusCode == http.StatusTooManyRequests {
		p.close(b, resp.Header.Get("Retry-After"))
	}
	return resp, err
}

// close keeps the longer of two times: an answer may come late.
func (p *hubPause) close(b bucket, retryAfter string) {
	secs, err := strconv.Atoi(retryAfter)
	if err != nil || secs <= 0 {
		return
	}
	wait := time.Duration(min(secs, int(pauseMost/time.Second))) * time.Second
	wait += rand.N(pauseJitter) //nolint:gosec // spreads requests, guards nothing
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if !p.until[b].After(now) {
		p.named[b] = time.Time{} // the pause it came with is over: an old long time says nothing now
	}
	p.named[b] = later(p.named[b], now.Add(namedFor(retryAfter)))
	if t := now.Add(wait); t.After(p.until[b]) {
		p.until[b] = t
	}
	if b == bucketAPI {
		p.quiet = now.Add(pollQuiet)
	}
}

// closedFor is how long a request of the bucket has to wait; a poll may wait longer.
func (p *hubPause) closedFor(b bucket, poll bool) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	until := p.until[b]
	if poll && p.quiet.After(until) {
		until = p.quiet
	}
	wait := until.Sub(p.now())
	if wait <= 0 && poll && p.first > 0 {
		return time.Second
	}
	return wait
}

// turn waits until a Git call may be sent. Until done is called no poll is.
func (p *hubPause) turn(ctx context.Context) (done func(), err error) {
	wait := p.closedFor(bucketAPI, false)
	if wait <= 0 {
		return func() {}, nil
	}
	p.count(1)
	done = func() { p.count(-1) }
	// Looked at again after each wait: a later refusal may have moved the time.
	for ; wait > 0; wait = p.closedFor(bucketAPI, false) {
		reopens := p.now().Add(wait)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-t.C:
			// A pause that ends with the deadline, or after it, keeps the call out too.
			if end, ok := ctx.Deadline(); !ok || reopens.Before(end) {
				continue
			}
			<-ctx.Done()
		}
		t.Stop()
		done()
		return nil, &heldError{reopens, ctx.Err()}
	}
	return done, nil
}

func (p *hubPause) count(by int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.first += by
}
