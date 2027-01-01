package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// notBuilt is what a repair run ends with until the real launch exists.
const notBuilt = "repair is not built yet"

// repairAskMax is the longest wait between two asks of the start after errors.
const repairAskMax = 30 * time.Second

// errNoRepairHub: the hub client cannot ask the start of a repair run.
var errNoRepairHub = errors.New("the hub client does not know repair runs")

// RepairHooks are the two steps of a conflict-repair run that are its own: preparing the
// copy before the start is asked, and the launch after the hub said ok. Nil fields take
// the production default: nothing to prepare, and a launch that starts no agent but ends
// the run as failed, until the real launch replaces it.
type RepairHooks struct {
	Prepare func(ctx context.Context, r *proto.Run) error
	Launch  func(ctx context.Context, r *proto.Run) error
	// CheckFor bounds the last check before the launch; 0 is askRepairFor.
	CheckFor time.Duration
}

// repairHub is the part of the hub client that asks the start of a repair run and ends it.
type repairHub interface {
	RepairStart(ctx context.Context, runID string) (string, error)
	RepairEnd(ctx context.Context, runID, reason string) (string, error)
}

// RepairStart asks whether the repair run may start, under the lease epoch of ctx.
func (c *Client) RepairStart(ctx context.Context, runID string) (string, error) {
	var out proto.RepairAnswer
	err := c.post(ctx, fmt.Sprintf(proto.PathRepairStartFmt, url.PathEscape(runID)), struct{}{}, &out)
	return out.Answer, err
}

// RepairEnd stores that the repair run ended without a delivery, under the lease epoch of ctx.
func (c *Client) RepairEnd(ctx context.Context, runID, reason string) (string, error) {
	var out proto.RepairAnswer
	err := c.post(ctx, fmt.Sprintf(proto.PathRepairEndFmt, url.PathEscape(runID)), proto.RepairEnd{Reason: reason}, &out)
	return out.Answer, err
}

// startRepair counts the run as active and works it apart from every other kind of run:
// a repair run never takes the launch path of a task (its retries, its report of a run that
// did not start).
func (l *Loop) startRepair(ctx context.Context, r *proto.Run, gone func()) {
	l.mu.Lock()
	l.active++
	l.mu.Unlock()
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer func() { l.mu.Lock(); l.active--; l.mu.Unlock() }()
		gone()
		if err := l.repair(ctx, r); err != nil {
			l.Log.Warn("repair run", zap.String("run", r.ID), zap.Error(err))
		}
	}()
}

// repair prepares, asks the hub for the start under its lease and launches only on ok and
// an answered last check. A cancel that the hub said is reported as exited and cleaned,
// however the ask ended; a lease that is gone, or a shutdown before an ok, writes nothing.
func (l *Loop) repair(ctx context.Context, r *proto.Run) error {
	hub, ok := l.Hub.(repairHub)
	if !ok {
		return errNoRepairHub // no report: the hub's deadline ends it
	}
	if r.Repair == nil || r.LeaseEpoch <= 0 {
		return errors.New("a repair run without its repair or lease epoch")
	}
	ctx, stop := context.WithCancel(proto.WithLeaseEpoch(ctx, r.LeaseEpoch))
	defer stop()
	var cancelled, gone atomic.Bool // what the hub said: ctx alone does not tell why it ended
	beat := func() bool {           // false: the run is not this attempt's any more
		rep, err := l.Hub.Report(ctx, r.ID, &proto.Report{State: model.RunPreparing})
		if err == nil && rep.Cancel {
			cancelled.Store(true)
		} else if runEnded(err) || errors.Is(err, ErrRevoked) {
			gone.Store(true)
		} else {
			return true
		}
		stop()
		return false
	}
	if !beat() {
		if gone.Load() {
			return nil
		}
		return l.repairStopped(r)
	}
	stopBeat := l.beating(func() { beat() })
	answer, err := l.askRepair(ctx, hub, r)
	stopBeat()
	if !cancelled.Load() && err == nil && answer == "stale_lease" {
		cancelled.Store(l.cancelAsked(r))
	}
	switch {
	case cancelled.Load():
		return l.repairStopped(r)
	case gone.Load():
		return nil
	case errors.Is(err, errPrepare):
		return l.endRepair(ctx, hub, r, err.Error())
	case err != nil || answer != "ok":
		return err // refused and stale_lease end this attempt; the hub settled the run
	}
	err = l.confirmStart(ctx, r)
	if errors.Is(err, errStoppedStart) {
		return l.repairStopped(r)
	}
	if err != nil {
		return err
	}
	return l.repairHooks().Launch(ctx, r)
}

// askRepairFor bounds the asks of one start: a hub that keeps failing does not hold a
// place of this machine for ever, and the hub's deadline ends the run after it.
const askRepairFor = 5 * time.Minute

// errPrepare: the copy could not be prepared; the run ends with this reason.
var errPrepare = errors.New("prepare the repair")

// askRepair prepares the copy and asks until the hub answers, the attempt stops or
// askRepairFor is over.
func (l *Loop) askRepair(ctx context.Context, hub repairHub, r *proto.Run) (string, error) {
	if p := l.repairHooks().Prepare; p != nil {
		if err := p(ctx, r); err != nil {
			return "", fmt.Errorf("%w: %w", errPrepare, err)
		}
	}
	ask, cancel := context.WithTimeout(ctx, askRepairFor)
	defer cancel()
	wait := time.Second
	for {
		answer, err := hub.RepairStart(ask, r.ID)
		if err == nil || finalAsk(err) || ask.Err() != nil {
			return answer, err
		}
		l.Log.Info("ask the start of a repair run again", zap.String("run", r.ID), zap.Error(err))
		sleepCtx(ask, wait)
		wait = min(2*wait, repairAskMax)
	}
}

// finalAsk: an answer that a retry cannot change. A refusal of the request itself is
// final, except a timeout or a limit of the hub.
func finalAsk(err error) bool {
	var he *HubError
	if errors.As(err, &he) {
		return he.Status < 500 && he.Status != 408 && he.Status != 429
	}
	return runEnded(err) || errors.Is(err, ErrRevoked)
}

// endRepair ends the run as failed with reason under its lease (the hub hands it over).
// The hub answers stale_lease also for a run whose cancel was asked: that one is stopped.
func (l *Loop) endRepair(ctx context.Context, hub repairHub, r *proto.Run, reason string) error {
	var answer string
	err := retryDelivery(ctx, func() (err error) {
		answer, err = hub.RepairEnd(ctx, r.ID, trimReason(reason))
		return err
	})
	if err == nil && answer == "stale_lease" && l.cancelAsked(r) {
		return l.repairStopped(r)
	}
	return err
}

// repairHooks are the hooks of this loop with the production defaults filled in.
func (l *Loop) repairHooks() RepairHooks {
	h := l.Repair
	if h.Launch == nil {
		h.Launch = l.repairNotBuilt
	}
	return h
}

// repairNotBuilt is the production launch until the real one exists: no agent, nothing
// pushed; the run is ended as failed under its lease, and the hub hands the task over.
func (l *Loop) repairNotBuilt(ctx context.Context, r *proto.Run) error {
	hub, ok := l.Hub.(repairHub)
	if !ok {
		return errNoRepairHub
	}
	return l.endRepair(ctx, hub, r, notBuilt)
}
