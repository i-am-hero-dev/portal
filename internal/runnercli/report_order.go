package runnercli

import (
	"context"
	"sync"

	"iamhero.dev/pkg/utc"
)

// reportOrder numbers the reports of this runner and lets the reports of one run
// go out one after another. The hub drops a report that a newer one overtook,
// which must never happen to an "exited".
type reportOrder struct {
	mu      sync.Mutex
	last    int64               // the highest number given out or heard of
	turns   map[string]*turnKey // of the runs that report now
	waiting map[string]bool     // runs whose turn is held by a loss that waits
}

type turnKey struct {
	free chan struct{} // holds one token while nobody has the turn
	uses int
}

// next is a number above every earlier one. It starts at the clock, so it also
// grows over a restart of the runner without being stored.
func (o *reportOrder) next() int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.last = max(o.last+1, utc.Now().UnixMicro())
	return o.last
}

// heard: the hub has applied this number already.
func (o *reportOrder) heard(n int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.last = max(o.last, n)
}

// keep marks a run whose turn is held by a loss that may be applied and waits.
func (o *reportOrder) keep(run string, held bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !held {
		delete(o.waiting, run)
		return
	}
	if o.waiting == nil {
		o.waiting = map[string]bool{}
	}
	o.waiting[run] = true
}

func (o *reportOrder) kept(run string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.waiting[run]
}

// turn waits until no other report of the run is on its way. The caller calls
// done once it has its answer or gave up.
func (o *reportOrder) turn(ctx context.Context, run string) (done func(), err error) {
	o.mu.Lock()
	if o.turns == nil {
		o.turns = map[string]*turnKey{}
	}
	k := o.turns[run]
	if k == nil {
		k = &turnKey{free: make(chan struct{}, 1)}
		k.free <- struct{}{}
		o.turns[run] = k
	}
	k.uses++
	o.mu.Unlock()
	leave := func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if k.uses--; k.uses == 0 {
			delete(o.turns, run)
		}
	}
	select {
	case <-k.free:
		return func() { k.free <- struct{}{}; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}
