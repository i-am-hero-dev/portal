package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// WithHolds makes the list read claims and open questions of the held tasks.
func (l *SessionList) WithHolds(h agentevent.HoldReader) *SessionList {
	l.holds = h
	return l
}

// WithMachines makes the list read when each machine's runner was last seen.
func (l *SessionList) WithMachines(m agentevent.MachineReader) *SessionList {
	l.machines = m
	return l
}

// runnersSeen is when the runner of each machine last called in. A failed read is
// "unknown": nothing is called gone.
func (l *SessionList) runnersSeen(ctx context.Context) map[string]time.Time {
	if l.machines == nil {
		return nil
	}
	seen, err := l.machines.RunnersSeen(ctx)
	if err != nil {
		return nil
	}
	return seen
}

// refineRows applies refine to the rows, from one batch query per source. A
// source that could not be read leaves the hook-only estimates as they are.
func refineRows(rows []model.SessionRow, holds map[bson.ObjectID]taskmodel.Hold, seen map[string]time.Time, now time.Time) {
	for i := range rows {
		s := &rows[i].Session
		var hold *taskmodel.Hold
		if h, ok := holds[idOf(s)]; ok && s.TaskID != nil {
			hold = &h
		}
		rows[i].Estimate = refine(rows[i].Estimate, s, hold, seen[machineKey(s)], now)
	}
}

func idOf(s *model.Session) bson.ObjectID {
	if s.TaskID == nil {
		return bson.NilObjectID
	}
	return *s.TaskID
}

func (l *SessionList) readHolds(ctx context.Context, rows []model.SessionRow) map[bson.ObjectID]taskmodel.Hold {
	if l.holds == nil {
		return nil
	}
	var ids []bson.ObjectID
	for i := range rows {
		if rows[i].TaskID != nil && !rows[i].Closed {
			ids = append(ids, *rows[i].TaskID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	holds, err := l.holds.TaskHolds(ctx, ids)
	if err != nil {
		return nil
	}
	return holds
}
