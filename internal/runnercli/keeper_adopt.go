package runnercli

import (
	"cmp"
	"context"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// grant is a session of an earlier runner process whose lease the hub confirmed.
type grant struct {
	run, id string
	epoch   int64
}

// adoption goes on with the sessions an earlier runner process left.
type adoption struct {
	c       *Client
	data    string
	log     *zap.Logger
	pool    *keeperPool // nil = only the leases are kept
	shared  *host.Host
	records map[string]keeperOwner
	beats   context.Context //nolint:containedctx // the life of the followers
}

// adopt follows an opened session, or tells the hub that it is lost. It
// reports whether the session is followed.
func (a *adoption) adopt(g grant) bool {
	of, o := a.shared, a.records[g.run]
	if a.pool != nil {
		of = a.pool.hostOf(g.run)
	}
	s, err := of.Get(g.id)
	if err != nil {
		a.report(g, err)
		if a.pool != nil {
			if err = a.pool.closeOwn(a.beats, g.run); err != nil {
				a.report(g, err)
			}
		}
		if o.backend == model.CodexPipeline {
			a.lostAfterKept(g, o.next, nil, nil)
		} else if o.hosted && o.lostIssue != "" {
			every := lostBeat
			if a.pool != nil {
				every = a.pool.beatEvery()
			}
			// The hub hears that the session is lost once its commands are closed.
			a.c.closeLostCommands(a.beats, g.run, g.id, g.epoch, every, a.log, func() { a.lost(g, model.KeeperFailed, nil) })
		}
		return false
	}
	if a.pool != nil && o.hosted {
		if cod, ok := s.(*hostedCodex); ok && !cod.ready() {
			a.lostAfterKept(g, o.next, s, func() {
				if err := of.Remove(g.id); err != nil {
					a.report(g, err)
				}
			})
			return false
		}
		a.pool.follow(&followed{run: g.run, id: g.id, epoch: g.epoch, next: o.next, s: s, restarted: true, stay: o.stay}, cmp.Or(o.lostIssue, attachIssue(s)))
		return true
	}
	if k, ok := s.(agent.Keeper); ok {
		go a.c.keepGrant(a.beats, k, a.data, g.run, g.epoch, a.log)
	}
	return false
}

func (a *adoption) report(g grant, err error) {
	a.log.Warn("keeper needs attention", zap.String("run", g.run), zap.String("session", g.id), zap.Error(err))
}

// lostAfterKept reports a Codex session that nobody will follow, after its kept events: a
// failed run takes none. A hub that does not take them is given a minute, beside the start.
func (a *adoption) lostAfterKept(g grant, next int64, s agent.Session, told func()) {
	if a.pool == nil {
		a.lost(g, model.CodexLost, told)
		return
	}
	if kept, err := a.pool.readKept(g.run); err == nil && len(kept.Events) == 0 {
		a.lost(g, model.CodexLost, told)
		return
	}
	a.c.later.Go(func() {
		lease, stop := a.c.renewing(proto.WithLeaseEpoch(a.beats, g.epoch), g.run, g.epoch, a.pool.beatEvery())
		defer stop()
		f := &followed{run: g.run, id: g.id, epoch: g.epoch, next: next, s: s}
		pub, err := a.pool.publisher(f)
		if err == nil {
			ctx, cancel := context.WithTimeout(lease, time.Minute)
			defer cancel()
			err = a.pool.sendKept(ctx, f, pub)
		}
		if err != nil {
			a.report(g, err)
		}
		if a.beats.Err() == nil { // a runner that stops tries again at its next start
			a.lost(g, model.CodexLost, told)
		}
	})
}

// lost tells the hub that a session has no agent; told runs once the hub has it.
func (a *adoption) lost(g grant, issue string, told func()) {
	every := lostBeat
	if a.pool != nil {
		every = a.pool.beatEvery()
	}
	err := a.c.tellLost(proto.WithLeaseEpoch(a.beats, g.epoch), a.log, a.data, g.run, g.id, issue, every, told)
	if err != nil {
		a.report(g, err)
	}
}
