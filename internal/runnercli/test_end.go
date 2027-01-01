package runnercli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// testTimes are shorter in tests; 0 = the default.
type testTimes struct {
	end   time.Duration // for the end of an attempt
	rest  time.Duration // for all of a job but its command
	again time.Duration // between two tries to end what is stuck
}

var errTestEndHangs = errors.New("could not stop what the tests left running: the clean-up does not come to an end")

// longestTest is how long the lease of a job is renewed. Its parts have limits of their
// own; this one holds also when a part hangs.
func (l *Loop) longestTest(j *proto.TestJob) time.Duration {
	rest := time.Hour
	if l.testTimes.rest != 0 {
		rest = l.testTimes.rest
	}
	return time.Duration(j.LimitSeconds)*time.Second + rest
}

// endTime is how long the end of an attempt may take before the job is called broken.
// A runner that stops leaves the rest to the next one.
func (l *Loop) endTime(ctx context.Context) time.Duration {
	switch {
	case l.testTimes.end != 0:
		return l.testTimes.end
	case ctx.Err() != nil:
		return 30 * time.Second
	}
	return 2 * time.Minute
}

// overWithin reports whether over was closed in that time.
func overWithin(over <-chan struct{}, limit time.Duration) bool {
	late := time.NewTimer(limit)
	defer late.Stop()
	select {
	case <-over:
		return true
	case <-late.C:
		return false
	}
}

// overOrStopped waits for the end of something. When the runner stops it does not wait
// for what hangs: the next runner goes on with its folder.
func (l *Loop) overOrStopped(ctx context.Context, over <-chan struct{}) {
	select {
	case <-over:
	case <-ctx.Done():
		overWithin(over, 5*time.Second)
	}
}

// endAttempt ends an attempt. An error: it took too long, also when a step of it hangs. It
// goes on until over is closed, always in the same goroutine, so two ends of one attempt
// never run side by side. When the runner stops it gives up after the try that runs.
func (l *Loop) endAttempt(ctx context.Context, a *testAttempt, log *zap.Logger) (over <-chan struct{}, err error) {
	const spare = 5 * time.Second // for the error of the last try, which says more
	limit, again := l.endTime(ctx), 30*time.Second
	if l.testTimes.again != 0 {
		again = l.testTimes.again
	}
	done, first := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(done)
		lerr := a.endWithin(context.WithoutCancel(ctx), limit)
		first <- lerr
		for lerr != nil && ctx.Err() == nil {
			log.Warn("test jobs wait: this one is not stopped yet", zap.Error(lerr))
			sleepCtx(ctx, again)
			lerr = a.endWithin(ctx, time.Minute)
		}
	}()
	late := time.NewTimer(limit + spare)
	defer late.Stop()
	stopping := ctx.Done()
	for {
		select {
		case err = <-first:
			return done, err
		case <-late.C:
			log.Warn("test jobs wait: the clean-up of this one hangs")
			return done, fmt.Errorf("%w in %s", errTestEndHangs, limit)
		case <-stopping:
			stopping = nil
			late.Reset(l.endTime(ctx) + spare)
		}
	}
}
