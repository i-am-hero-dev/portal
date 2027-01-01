package runnercli

import (
	"context"
	"errors"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/codex"

	"iamhero.dev/internal/runner/proto"
)

// gatherFor is how long an event that nobody waits for may wait for more of them: every
// request counts against the runner's limit on the hub.
const gatherFor = time.Second

// urgent reports an event that leaves at once, with what waits before it: somebody acts on
// it, or nothing may follow it for long. A kind that is not listed as quiet is urgent.
func urgent(e *agent.Event) bool {
	switch e.Kind {
	case agent.EventSent, agent.EventText, agent.EventToolUse, agent.EventToolResult, agent.EventTask, agent.EventGoal, agent.EventOther:
		return e.Err != "" || e.Detached
	}
	return true
}

// batches groups the events of a stream. A batch is ready with an urgent event, at the most
// the hub takes, when the stream ends, or wait after its first event; until the reader
// takes it, it goes on to grow up to the first two of these.
func batches(ctx context.Context, in <-chan agent.Event, wait time.Duration) <-chan []agent.Event {
	out := make(chan []agent.Event)
	go func() {
		defer close(out)
		var batch []agent.Event
		var due <-chan time.Time
		waited := false
		for in != nil || len(batch) > 0 {
			from, to := in, chan<- []agent.Event(nil)
			full := len(batch) == proto.MaxSessionEvents || len(batch) > 0 && urgent(&batch[len(batch)-1])
			if full {
				from = nil
			}
			if len(batch) > 0 && (full || waited || in == nil) {
				to = out
			}
			select {
			case <-ctx.Done():
				return // drain reads what is left from the session's log
			case e, ok := <-from:
				if !ok {
					in = nil
					continue
				}
				if len(batch) == 0 {
					due = time.After(wait)
				}
				batch = append(batch, e)
			case <-due:
				waited, due = true, nil
			case to <- batch:
				batch, due, waited = nil, nil, false
			}
		}
	}()
	return out
}

// take notes what a batch says before it is sent: a note must not depend on the rest of a
// batch reaching the hub. A keeper that was lost ends the batch: its note is not sent, and
// lost says so.
func (p *keeperPool) take(f *followed, relay *approvalRelay, batch []agent.Event) (send []agent.Event, lost bool, err error) {
	cod, isCodex := f.session().(*hostedCodex)
	for i := range batch {
		ev := &batch[i]
		relay.learn(ev)
		if ev.Detached {
			return batch[:i], true, err // the agent may run on, and still wait for an answer
		}
		if isCodex && ev.Err == codex.ErrHistoryGap.Error() {
			ev.Kind = "gap"
			ev.Raw = nil
		}
		// A failed note does not keep the later events from being noted.
		err = errors.Join(err, p.noteLimit(f, ev), p.noteTurn(f, ev))
		if isCodex && ev.Seq > f.held { // what a retry answered is told again
			p.warnPasses(f.run, cod.passes.notice(ev))
		}
	}
	return batch, false, err
}
