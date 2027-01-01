package runnercli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// keptAway is how long rate limits may keep the repos of one review away, all waits together.
const keptAway = 10 * time.Minute

func limited(err error) bool {
	_, is := rateLimited(err)
	return is
}

// rateWait is what rate limits took of the preparation of one review.
type rateWait struct {
	run   string
	log   *zap.Logger
	spent time.Duration
}

// retry runs a step of the preparation again for as long as the hub refuses it because there
// are too many requests: a review without a repo of the project judges less than it says.
func (w *rateWait) retry(ctx context.Context, what string, step func() error) error {
	for {
		began := utc.Now()
		err := step()
		wait, refused := rateLimited(err)
		if !refused || ctx.Err() != nil {
			return err
		}
		// Not before the named time, also when it is longer than rateLimited waits.
		var he *HubError
		if errors.As(err, &he) {
			if secs, convErr := strconv.Atoi(he.RetryAfter); convErr == nil {
				wait = max(wait, time.Duration(secs)*time.Second)
			}
		}
		w.spent += utc.Now().Sub(began)
		left := keptAway - w.spent
		w.log.Warn("the hub's rate limit keeps the review waiting", zap.String("run", w.run), zap.String("for", what),
			zap.Duration("wait", wait), zap.Error(err))
		t := time.NewTimer(min(wait, left))
		select {
		case <-ctx.Done():
			t.Stop()
		case <-t.C:
		}
		if ctx.Err() != nil {
			return fmt.Errorf("wait for %s: %w", what, ctx.Err())
		}
		if wait >= left { // the same in a minute: no second launch with ten minutes of its own
			return hopeless{fmt.Errorf("the hub's rate limit kept %s away for 10 minutes, no review: %w", what, err)}
		}
		w.spent += wait
	}
}
