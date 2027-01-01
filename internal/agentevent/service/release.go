package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

// switchTries: the row can change between the read and the write, for example
// when the hook and the MCP call tell of one release at the same moment.
const switchTries = 3

// EndTask ends what the session does on a task that it released at `at`. What
// follows is of the task that it still holds, if there is one.
//
// The MCP call and the hook both tell of a release. The first one sets the times,
// the other one finds it done. A task that the session holds again stays as it is.
func (s *Service) EndTask(ctx context.Context, sessionID string, b model.Binding, at time.Time) error {
	return s.endTask(ctx, nil, sessionID, b, at)
}

// endTask: before is the session as the caller read it, nil when it did not.
func (s *Service) endTask(ctx context.Context, before *model.Session, sessionID string, b model.Binding, at time.Time) error {
	// The claim is gone already, so a caller that hangs up must not leave the rest undone.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	own := true // at is when b was let go; not so for a task that is ended after it
	for range switchTries {
		done, next, err := s.tryEndTask(ctx, before, sessionID, b, at, own)
		if err != nil || done && next == nil {
			return err
		}
		if done {
			// Its own release may have found nothing to end before this one opened it.
			if gone, err := s.letGo(ctx, next.TaskID); err != nil || !gone {
				return err
			}
			b, own = *next, false
		}
	}
	return errors.New("the session changed during every try to end its task")
}

// tryEndTask returns what the session goes on with, nil when nothing changed or follows.
func (s *Service) tryEndTask(ctx context.Context, before *model.Session, sessionID string, b model.Binding, at time.Time, own bool) (bool, *model.Binding, error) {
	row, err := s.cfg.Storage.FindSession(ctx, sessionID)
	if err != nil && !errors.Is(err, agentevent.ErrSessionNotFound) {
		return false, nil, fmt.Errorf("load session: %w", err)
	}
	ivs, err := s.intervalsOf(ctx, sessionID)
	if err != nil {
		return false, nil, err
	}
	open, bound := openOn(ivs, b.TaskID), row.Bound() && *row.TaskID == b.TaskID
	if open == nil && !bound {
		return true, nil, nil
	}
	held, err := s.heldBy(ctx, row, sessionID, ivs, b.TaskID, at)
	if err != nil {
		return false, nil, err
	}
	if held[b.TaskID] != nil {
		return true, nil, nil
	}
	next, start := lastClaimed(held, ivs), true
	if cur := newestOpen(ivs); open == nil && cur != nil && held[cur.TaskID] != nil {
		next, start = cur.Binding(), false
	}
	if row != nil && (row.Closed || before != nil && (before.Closed || before.Bound() && !row.Bound())) {
		next = nil // the session ended
	}
	if row != nil && row.Bound() && !bound && model.NewerClaim(row.BindID, open.BindID) {
		next = nil // a claim that is being stored right now
	} else if row != nil {
		var released time.Time // of the claim on the row, when it is the one that ends
		if bound && own {
			released = at
		}
		moved, err := s.cfg.Storage.MoveBinding(ctx, row, next, released)
		if err != nil || !moved {
			return false, nil, err
		}
	}
	sw := &model.IntervalSwitch{End: open, At: at, Next: next, From: model.StartAfter(at)}
	if !start {
		sw.Next = nil
	}
	if s.cfg.Intervals == nil || sw.End == nil && sw.Next == nil {
		return true, next, nil
	}
	return true, next, s.cfg.Intervals.SwitchInterval(ctx, sessionID, sw)
}

func (s *Service) intervalsOf(ctx context.Context, sessionID string) ([]model.Interval, error) {
	if s.cfg.Intervals == nil {
		return nil, nil
	}
	return s.cfg.Intervals.IntervalsForSession(ctx, sessionID)
}

func openOn(ivs []model.Interval, taskID bson.ObjectID) *model.Interval {
	for i := range ivs {
		if ivs[i].TaskID == taskID && ivs[i].To == nil {
			return &ivs[i]
		}
	}
	return nil
}

func newestOpen(ivs []model.Interval) (newest *model.Interval) {
	for i := range ivs {
		if ivs[i].To == nil && (newest == nil || !model.NewerClaim(newest.BindID, ivs[i].BindID)) {
			newest = &ivs[i]
		}
	}
	return newest
}
