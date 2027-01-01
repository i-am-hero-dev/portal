package push

import (
	"context"
	"math/rand/v2"
	"time"

	"go.uber.org/zap"
)

// Defaults of the loop.
const (
	DefaultDebounce = 2 * time.Second // editors save in several steps
	DefaultRescan   = 10 * time.Minute
	maxSettle       = 30 * time.Second // a steady stream of events cannot hold a pass back longer
	backoffBase     = 5 * time.Second
	backoffCap      = 15 * time.Minute
)

// Loop keeps a mirror up to date: a pass at start, a pass shortly after the
// folder changes, and a full pass every Rescan whatever the watcher said.
// A failed pass is retried with growing waits, so a host that is down or a
// laptop that is offline costs almost nothing and recovers by itself: the
// next pass is a plain comparison, so nothing is lost in between.
type Loop struct {
	Syncer   *Syncer
	Debounce time.Duration // 0 means DefaultDebounce
	Rescan   time.Duration // 0 means DefaultRescan
	NoWatch  bool          // rescan only (tests, or a folder the system cannot watch)
	// Wait overrides the wait after the n-th failed pass in a row (tests);
	// nil means Backoff with jitter.
	Wait func(fails int) time.Duration
	Log  *zap.Logger
}

// Run works until ctx ends. It never returns an error for a failed pass: the
// loop's job is to keep trying, and every failure is logged.
func (l *Loop) Run(ctx context.Context) {
	debounce, rescan := orDefault(l.Debounce, DefaultDebounce), orDefault(l.Rescan, DefaultRescan)
	kick := make(chan struct{}, 1)
	if !l.NoWatch {
		startWatcher(ctx, l.Syncer.Dir, l.Syncer.Filter.Include, kick, l.Log)
	}
	timer := time.NewTimer(0) // the first pass runs at once
	defer timer.Stop()
	fails := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-kick:
			if !settle(ctx, kick, debounce) {
				return
			}
		}
		wait := rescan
		if ok := l.pass(ctx); ok {
			fails = 0
		} else {
			fails++
			wait = l.failWait(fails)
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(wait)
	}
}

func (l *Loop) failWait(fails int) time.Duration {
	if l.Wait != nil {
		return l.Wait(fails)
	}
	return Backoff(fails, rand.Float64()) //nolint:gosec // jitter to spread retries, not a secret
}

// pass runs one pass and logs it; true when everything was sent.
func (l *Loop) pass(ctx context.Context) bool {
	res, err := l.Syncer.Once(ctx)
	switch {
	case ctx.Err() != nil:
		return true
	case err != nil:
		l.Log.Warn("push pass failed, will retry", zap.Error(err))
		return false
	case len(res.Failed) > 0:
		l.Log.Warn("push pass left files unsent, will retry", zap.Int("failed", len(res.Failed)))
		return false
	case res.Uploaded+res.Deleted > 0:
		l.Log.Info("pushed", zap.Int("uploaded", res.Uploaded), zap.Int("deleted", res.Deleted))
	}
	return true
}

// settle waits until the folder has been quiet for debounce, but at most
// maxSettle. False means the context ended.
func settle(ctx context.Context, kick <-chan struct{}, debounce time.Duration) bool {
	limit := time.NewTimer(maxSettle)
	defer limit.Stop()
	for {
		quiet := time.NewTimer(debounce)
		select {
		case <-ctx.Done():
			quiet.Stop()
			return false
		case <-kick:
			quiet.Stop()
		case <-quiet.C:
			return true
		case <-limit.C:
			quiet.Stop()
			return true
		}
	}
}

// Backoff is the wait after the n-th failure in a row: 5 s, 10 s, 20 s ...
// up to 15 minutes, spread by up to 20 % either way (r is a number in [0,1))
// so many machines that lost the host together do not return together.
func Backoff(n int, r float64) time.Duration {
	d := backoffBase
	for i := 1; i < n && d < backoffCap; i++ {
		d *= 2
	}
	if d > backoffCap {
		d = backoffCap
	}
	return time.Duration(float64(d) * (0.8 + 0.4*r))
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}
