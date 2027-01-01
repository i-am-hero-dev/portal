package runnercli

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

var errStreamClosed = errors.New("event stream closed without exit")

// follow delivers one session to the hub until it ends. One that lost its agent is held for a person.
func (p *keeperPool) follow(f *followed, issue string) {
	p.wg.Add(1)
	p.busy.Store(f.run, true)
	f.slot = p.newSlot(f.s)
	f.slot.take() // before the caller lets go of its own
	f.review = p.isReview(f.run) // as startSession noted it, in this process or an earlier one
	uncount := p.countReview(f)
	go func() {
		defer p.wg.Done()
		defer p.busy.Delete(f.run)
		defer uncount()
		defer f.slot.leave()
		ctx, cancel := context.WithCancel(beaten(proto.WithLeaseEpoch(p.ctx, f.epoch)))
		defer cancel()
		done := make(chan struct{})
		stopHold := make(chan struct{})
		go func() {
			defer close(done)
			if err := p.deliverAndHold(ctx, f, issue, stopHold); err != nil && ctx.Err() == nil {
				s := f.session()
				if aborts(err) {
					err = p.abortStream(ctx, s, f.run, f.id, err)
				} else if k, ok := s.(agent.Keeper); ok {
					endCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					err = errors.Join(err, k.Detach(endCtx))
					finish()
				}
				p.log.Warn("hosted session needs attention", zap.String("run", f.run), zap.Error(err))
			}
		}()
		tick := time.NewTicker(min(p.beatEvery(), stopWithin)) // the beat brings the owner's Stop
		defer tick.Stop()
		last := utc.Now()
		stopRequested := false
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				<-done
				return
			case <-tick.C:
				beat, end := context.WithTimeout(ctx, 5*time.Second)
				reply, err := p.hub.Readopt(beat, f.run, f.epoch)
				end()
				if err == nil && reply.Cancel && !stopRequested {
					stopRequested = true
					// An agent that reads no input takes over a minute to end,
					// whatever the time limit says. The heartbeat goes on, or
					// the hub would give the session up meanwhile.
					p.wg.Add(1)
					go func() {
						defer p.wg.Done()
						defer close(stopHold)
						stop, release := context.WithTimeout(ctx, 10*time.Second)
						defer release()
						if e := f.stop(stop); e != nil {
							p.log.Warn("stop hosted session", zap.Error(e))
						}
					}()
					continue
				}
				if err == nil && model.IsLive(reply.State) {
					last = utc.Now()
					continue
				}
				if err != nil && !runEnded(err) && utc.Now().Sub(last) < 70*time.Second {
					continue
				}
				cancel()
				<-done
				if k, ok := f.session().(agent.Keeper); ok {
					endCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					if e := k.Detach(endCtx); e != nil {
						p.log.Warn("detach stale session", zap.Error(e))
					}
					finish()
				}
				return
			}
		}
	}()
}

func (p *keeperPool) deliver(ctx context.Context, f *followed) (err error) {
	s, run, id, epoch := f.session(), f.run, f.id, f.epoch
	pub, err := p.publisher(f)
	if err != nil {
		return err
	}
	_, isCodex := s.(*hostedCodex)
	relay := approvalRelay{codex: isCodex}
	defer relay.stopJudging()
	defer func() { p.drain(ctx, f, pub, &relay, err) }()
	if err = p.opening(ctx, f, pub); err != nil {
		return err
	}
	reading, endReading := context.WithCancel(ctx)
	defer endReading()
	stream, err := s.Events(reading, pub.confirmed)
	if err != nil {
		return err
	}
	groups := batches(reading, spool(reading, stream, spoolMost), gatherFor)
	if err = p.tellEndedTurn(ctx, f); err != nil && !runEnded(err) { // of an earlier runner process
		return err
	}
	ended, stopped, code, reason := false, false, -1, "agent exited before completing its turn"
	poll := time.NewTicker(p.pollEvery())
	defer poll.Stop()
	due := false
	for {
		var batch []agent.Event
		batch, due, err = nextStep(ctx, poll.C, groups, due)
		if err != nil {
			return err
		}
		if due {
			var finished bool
			if finished, code, reason, err = p.maintain(ctx, f, &relay, ended, code, reason); err != nil {
				return err
			}
			ended = ended || finished
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var lost bool
		if batch, lost, err = p.take(f, &relay, batch); err != nil {
			return err
		}
		if n := len(batch); n > 0 {
			pub.goesOn = f.endedAtLimit(&batch[n-1]) && !f.limit.Over
			if err = p.publishServing(ctx, f, &relay, pub, batch); err != nil {
				return err
			}
			f.next = pub.confirmed + 1
		}
		if lost {
			return errKeeperLost
		}
		for _, ev := range batch {
			if ev.Seq <= f.held && !ended && ev.Kind != agent.EventTurnEnd {
				relay.recall(&ev, s.Pending())
				continue // what the retry answered, told again
			}
			switch ev.Kind {
			case agent.EventApproval, agent.EventApprovalDone:
				relay.observe(&ev)
				if err = relay.sync(ctx, p, s, run, id, epoch); err != nil {
					return err
				}
			case agent.EventIntervention:
				return lostKeeperReason(&relay)
			case agent.EventStopped:
				stopped = true
			case agent.EventAccepted:
				if isCodex {
					continue
				}
				var e error
				peek := func(ctx context.Context) { _, e = p.processCommand(ctx, run, id, proto.CommandPeek) }
				if err = p.serving(ctx, f, &relay, peek); err != nil {
					return err
				}
				if e != nil {
					p.log.Warn("confirm command", zap.Error(e))
				}
			case agent.EventTurnEnd:
				failed := ev.Turn == nil || ev.Turn.IsError
				if p.sitsOut(ctx, f, &ev) {
					continue
				}
				p.syncLimit(ctx, f) // there may be no next look
				if f.stay && !failed && !f.isStopping() {
					if err = p.tellEndedTurn(ctx, f); err == nil {
						continue
					}
					if !runEnded(err) {
						return err
					}
				}
				more, why, e := p.nextTurn(ctx, f, s, pub, &ev)
				if e != nil {
					return e
				}
				if more {
					continue
				}
				ended, reason = true, why
				if failed {
					reason = f.whyFailed(&ev)
				} else if why == "" {
					code = 0
				}
				if err = p.stopAgent(ctx, s, run); err != nil {
					return err
				}
			case agent.EventExited:
				if !ended && !stopped && !isCodex {
					return lostKeeperReason(&relay)
				}
				if !ended && !isCodex {
					p.sealCommands(ctx, run, id)
				}
				if code != 0 {
					reason = p.failedReason(ctx, f, cmp.Or(ev.Err, reason))
				}
				finished := code == 0 && !f.isStopping()
				if why := p.closeWork(ctx, run, finished); reason == "" {
					reason = why
				}
				if err = retryDelivery(ctx, func() error { return pub.Finish(ctx, s.Log(), code, reason) }); err != nil {
					return err
				}
				return p.cleanAndReport(ctx, run, id, finished)
			}
		}
	}
}
