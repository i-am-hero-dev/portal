package runnercli

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"
)

// drainFor bounds the last send of a runner that stops.
const drainFor = 5 * time.Second

// stopWithin keeps a Stop of the owner within 5 s of the agent; beats have their own budget.
const stopWithin = 4 * time.Second

var errKeptBefore = errors.New("older events are kept: these go after them")

// drain sends, when the runner stops, what the session's log has that the hub has not
// confirmed. The log and not the channels of the loop: it has every accepted event. After a
// delivery that failed while the runner goes on, a Codex session's events are kept.
func (p *keeperPool) drain(ctx context.Context, f *followed, pub *KeeperPublisher, relay *approvalRelay, failed error) {
	cod, isCodex := f.session().(*hostedCodex)
	stopping := ctx.Err() != nil
	if !stopping {
		if !isCodex || failed == nil || errors.Is(failed, errKeeperLost) || runEnded(failed) {
			return
		}
	} else {
		failed = nil
	}
	// A broken stream still has to interrupt the turn, which a detached session cannot.
	if isCodex && cod.Session != nil && !aborts(failed) {
		cod.Session.Detach() // no event is added after the look at the log
	}
	log := f.session().Log()
	if log == nil {
		return
	}
	if f.limit == nil {
		if err := p.loadLimit(f); err != nil {
			failed = err // without the limit nothing can be noted right: keep, do not send
		}
	}
	events, err := log.Since(pub.confirmed)
	if err == nil {
		err = p.sendRest(ctx, f, pub, relay, events, failed)
	}
	if err != nil {
		p.log.Warn("the last events before the stop are not sent", zap.String("run", f.run), zap.Error(err))
	}
}

// sendRest notes and sends the events one turn at a time: the end of a turn decides how
// its usage counts. After a send that failed the rest is noted all the same and kept.
func (p *keeperPool) sendRest(ctx context.Context, f *followed, pub *KeeperPublisher, relay *approvalRelay,
	events []agent.Event, sendErr error) error {
	if i := slices.IndexFunc(events, func(e agent.Event) bool { return e.Detached }); i >= 0 {
		events = events[:i] // the agent may run on
	}
	last, done := context.WithTimeout(context.WithoutCancel(ctx), drainFor)
	defer done()
	if _, err := os.Stat(p.keptPath(f.run)); err == nil {
		sendErr = errKeptBefore
	}
	var goesOn []int64
	for rest := events; len(rest) > 0; {
		n := turnOf(rest)
		part, _, err := p.take(f, relay, rest[:n])
		if err != nil && sendErr == nil {
			sendErr = err // nothing is confirmed past a note that failed; the rest is noted and kept
		}
		end := &part[len(part)-1]
		pub.goesOn = end.Kind == agent.EventTurnEnd && f.endedAtLimit(end) && !f.limit.Over
		if pub.goesOn {
			goesOn = append(goesOn, end.Seq)
		}
		if sendErr == nil {
			sendErr = pub.PublishAll(last, part)
		}
		rest = rest[n:]
	}
	if sendErr == nil || runEnded(sendErr) {
		return nil
	}
	return errors.Join(sendErr, p.keep(f, pub, events, goesOn))
}

// turnOf is how many of the events go up to and with the first end of a turn, at most up to
// a hole in their numbers.
func turnOf(events []agent.Event) int {
	for i := range events {
		if events[i].Kind == agent.EventTurnEnd || i+1 < len(events) && events[i+1].Seq != events[i].Seq+1 {
			return i + 1
		}
	}
	return len(events)
}

// aborts reports a stream that cannot go on: the follower stops the agent and reports the exit.
func aborts(err error) bool {
	return errors.Is(err, agent.ErrGap) || errors.Is(err, errStreamClosed) || errors.Is(err, agent.ErrLogClosed)
}

// opening is what a follower does before it reads the stream.
func (p *keeperPool) opening(ctx context.Context, f *followed, pub *KeeperPublisher) error {
	if err := p.loadLimit(f); err != nil {
		return err
	}
	// An earlier runner may have kept events because a note failed: they are noted again,
	// which changes nothing for those that were, and only then sent.
	kept, err := p.readKept(f.run)
	if err == nil {
		f.receipts = kept.Receipts
		_, _, err = p.take(f, &approvalRelay{codex: true}, kept.Events)
	}
	if err != nil {
		return err
	}
	return p.sendKept(ctx, f, pub)
}

// publishServing sends a batch while the loop goes on with the approvals: an answer must
// reach the agent also while a long batch is on its way. Only this goroutine has the relay.
func (p *keeperPool) publishServing(ctx context.Context, f *followed, relay *approvalRelay,
	pub *KeeperPublisher, batch []agent.Event) error {
	// Known to the relay before the send: one unseen request holds back every answer.
	for i := range batch {
		if batch[i].Kind == agent.EventApproval && batch[i].Seq > f.held {
			relay.observe(&batch[i])
		}
	}
	var sent error
	err := p.serving(ctx, f, relay, func(sending context.Context) {
		sent = retryDelivery(sending, func() error { return pub.PublishAll(sending, batch) })
	})
	return errors.Join(err, sent)
}
