package runnercli

import (
	"context"
	"time"

	"iamhero.dev/pkg/utc"
)

// turnWait is how long the removal of old folders waits for the copies of reviews, all
// waits of one look together. After that it removes beside them: the cache must not grow without end.
const turnWait = 5 * time.Minute

// copyTurns is what the removal of old folders knows of the copies for reviews.
type copyTurns struct {
	slot   chan struct{} // what a copy holds
	wait   time.Duration // turnWait
	hurry  bool          // the disk is short: nothing waits
	turn   partTurn      // of the look that runs
	waited bool          // it had to wait
}

// partTurn waits until one part of an old cache may go. The part is removed before done is
// called. An error means that the runner stops.
type partTurn func() (done func(), err error)

func (p partTurn) take() (done func(), err error) {
	if p == nil {
		return func() {}, nil
	}
	return p()
}

// begin starts a look. It lets the removal of old folders and the copies for reviews take turns on the disk:
// a removal of 44 GB beside them made git run out of its time. The slot is held for one
// part only, so a copy never waits for a whole folder. Without a slot, or when the disk is
// short, nothing waits.
func (g *copyTurns) begin(ctx context.Context) {
	g.turn, g.waited = nil, false
	if g.slot == nil || g.hurry {
		return
	}
	left := g.wait
	g.turn = func() (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		select { // also when no time is left
		case g.slot <- struct{}{}:
			return func() { <-g.slot }, nil
		default:
		}
		g.waited = true
		waited := utc.Stopwatch()
		over := time.NewTimer(max(left, 0))
		defer over.Stop()
		select {
		case g.slot <- struct{}{}:
			left -= waited()
			return func() { <-g.slot }, nil
		case <-over.C:
			left = 0
			return func() {}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
