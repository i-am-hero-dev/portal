package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Why an episode was closed without or before a push, stored on the episode.
const (
	whyPaused  = "hosted notification paused"
	whyOver    = "the session spoke again, ended or let go of the task"
	whyWaiting = "the session is waiting for the owner's answer"
	whyNoClaim = "the session no longer holds the task's claim"
	whyGone    = model.StallMachineGone
)

// closeNoLonger closes every open episode that no longer qualifies (see
// recheck): the next event, the end of the session, a lapsed or taken claim,
// a question to the owner or a gone machine all end an episode.
func (w *Watchdog) closeNoLonger(ctx context.Context, now time.Time) (int, error) {
	closed := 0
	var after bson.ObjectID
	for {
		open, err := w.cfg.Stalls.OpenStalls(ctx, after, maxOpen)
		if err != nil {
			return closed, fmt.Errorf("list open stalls: %w", err)
		}
		reasons, err := w.recheck(ctx, open, now)
		if err != nil {
			return closed, err
		}
		for i := range open {
			why, ok := reasons[open[i].ID]
			if !ok || why == whyPaused {
				continue
			}
			if err := w.cfg.Stalls.CloseStall(ctx, open[i].ID, now, why); err != nil {
				return closed, err
			}
			closed++
		}
		if len(open) < maxOpen {
			return closed, nil
		}
		after = open[len(open)-1].ID
	}
}

// recheck says, for each episode that no longer qualifies, why. An episode
// qualifies while its session is the same silent holder: same last event, not
// ended, still on the task, still holding the task's active claim, with no
// open question to the owner and a machine that is not gone. It reads the
// current state of each, never the state found when the episode opened, so it
// is safe to call right before a push as well as in the sweep.
func (w *Watchdog) recheck(ctx context.Context, eps []model.Stall, now time.Time) (map[bson.ObjectID]string, error) {
	out := map[bson.ObjectID]string{}
	sessions := make([]*model.Session, len(eps))
	var live []model.Session
	for i := range eps {
		if !eps[i].RunID.IsZero() {
			if w.cfg.Hosted == nil {
				out[eps[i].ID] = whyOver
				continue
			}
			rows, loadErr := w.cfg.Hosted(ctx, now, &eps[i])
			if loadErr != nil {
				return nil, loadErr
			}
			if len(rows) == 0 || rows[0].SessionID != eps[i].SessionID {
				out[eps[i].ID] = whyOver
			} else if rows[0].Paused {
				out[eps[i].ID] = whyPaused
			}
			continue
		}
		sess, err := w.cfg.Stalls.SessionOf(ctx, eps[i].TenantID, eps[i].SessionID)
		if err != nil && !errors.Is(err, agentevent.ErrSessionNotFound) {
			return nil, fmt.Errorf("load stalled session: %w", err)
		}
		if eps[i].Over(sess) {
			out[eps[i].ID] = whyOver
			continue
		}
		sessions[i] = sess
		live = append(live, *sess)
	}
	held, err := w.heldBy(ctx, live)
	if err != nil {
		return nil, err
	}
	var seen map[string]map[string]time.Time
	if w.cfg.Machines != nil && len(live) > 0 {
		if seen, err = w.cfg.Machines.RunnersSeen(ctx); err != nil {
			return nil, fmt.Errorf("read runners: %w", err)
		}
	}
	for i := range eps {
		sess := sessions[i]
		if sess == nil {
			continue
		}
		var hold *taskmodel.Hold
		if h, ok := held[eps[i].TenantID][eps[i].TaskID]; ok {
			hold = &h
		}
		switch refine(model.EstimateStuck, sess, hold, seen[eps[i].TenantID][machineKey(sess)], now) {
		case model.EstimateWaiting:
			out[eps[i].ID] = whyWaiting
		case model.EstimateIdle:
			out[eps[i].ID] = whyNoClaim
		case model.EstimateOffline:
			out[eps[i].ID] = whyGone
		}
	}
	return out, nil
}
