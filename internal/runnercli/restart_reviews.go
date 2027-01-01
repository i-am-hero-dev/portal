package runnercli

import (
	"os"
	"path/filepath"
	"time"

	"iamhero.dev/pkg/utc"
)

// A restart takes a Codex agent with it and the work is lost, so it waits for the hosted
// reviews that work. It ends none of them; other kept sessions do not hold it.

// restartBound is how long a restart that is due waits for them: the time of a review.
const restartBound = 2 * time.Hour

// reviewMark says, in the folder of the run's keeper, that the run is a review. It is where
// no agent writes, and a later process learns it from there.
const reviewMark = "review"

// isReview says whether the session of the run is a hosted review.
func (p *keeperPool) isReview(run string) bool {
	_, err := os.Stat(filepath.Join(keeperBase(p.data, run), reviewMark))
	return err == nil
}

// countReview counts a followed review until the returned call.
func (p *keeperPool) countReview(f *followed) (done func()) {
	if !f.review {
		return func() {}
	}
	p.reviews.Store(f.run, f)
	return func() { p.reviews.CompareAndDelete(f.run, f) }
}

// reviewsAtWork is how many reviews are followed, and whether one of them sits out a usage
// limit so far away that it puts a restart off, see restartDue.
func (p *keeperPool) reviewsAtWork() (n int, far bool) {
	if p == nil {
		return 0, false
	}
	p.reviews.Range(func(_, v any) bool {
		n++
		if f, ok := v.(*followed); ok {
			far = far || time.Unix(f.farUntil.Load(), 0).Sub(utc.Now()) > longWait
		}
		return true
	})
	return n, far
}

// noteLimit keeps the reset a review waits for, 0 = none, where the lease loop can read it.
func (f *followed) noteLimit(h *hostedLimit) {
	until := int64(0)
	if h != nil && h.waiting() {
		until = h.Until.Unix()
	}
	f.farUntil.Store(until)
}
