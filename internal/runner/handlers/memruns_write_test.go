package handlers_test

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

func (m *memRuns) expectWrites(s *mocks.RunStorage) {
	e := s.EXPECT()
	e.Create(anything, anything).RunAndReturn(m.create).Maybe()
	e.Lease(anything, anything, anything, anything, anything, anything, anything).RunAndReturn(m.lease).Maybe()
	e.UpdateByRunner(anything, anything, anything, anything, anything).RunAndReturn(
		func(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, set bson.D) (*model.Run, error) {
			return m.updateByRunner(ctx, tenantID, id, runnerID, nil, set)
		}).Maybe()
	e.ReportByRunner(anything, anything, anything, anything).RunAndReturn(
		func(ctx context.Context, seen *model.Run, runnerID bson.ObjectID, set bson.D) (*model.Run, error) {
			return m.updateByRunner(ctx, seen.TenantID, seen.ID, runnerID, seen, set)
		}).Maybe()
	e.Set(anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, id bson.ObjectID, set bson.D) error {
			m.setWhen(tenantID, id, set, func(*model.Run) bool { return true })
			return nil
		}).Maybe()
	e.SetIfLive(anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error) {
			return m.setWhen(tenantID, id, withLive(set), func(r *model.Run) bool { return r.Live }), nil
		}).Maybe()
	e.FailLive(anything, anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, id bson.ObjectID, reason string, now time.Time) (bool, error) {
			set := bson.D{{Key: "state", Value: model.RunFailed}, {Key: "reason", Value: reason}, {Key: "updatedAt", Value: now}}
			return m.setWhen(tenantID, id, withLive(set), func(r *model.Run) bool { return r.Live }), nil
		}).Maybe()
	e.SetIfQueued(anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error) {
			return m.setWhen(tenantID, id, withLive(set), func(r *model.Run) bool { return r.State == model.RunQueued }), nil
		}).Maybe()
	e.StopLive(anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, id bson.ObjectID, now time.Time) (bool, error) {
			set := bson.D{{Key: "cancelRequested", Value: true}, {Key: "updatedAt", Value: now}}
			return m.setWhen(tenantID, id, set, func(r *model.Run) bool {
				return r.Live && (r.Orchestrator == nil || r.State != model.RunExited)
			}), nil
		}).Maybe()
	e.RequeueIfUnconfirmed(anything, anything, anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, id bson.ObjectID, runnerID *bson.ObjectID, epoch int64, set bson.D) (bool, error) {
			return m.setWhen(tenantID, id, withLive(set), func(r *model.Run) bool {
				return r.State == model.RunPreparing && !r.Confirmed && r.LeaseEpoch == epoch &&
					r.RunnerID != nil && runnerID != nil && *r.RunnerID == *runnerID
			}), nil
		}).Maybe()
	m.expectLists(s)
}

// setWhen writes set on the run of the tenant when ok says so.
func (m *memRuns) setWhen(tenantID string, id bson.ObjectID, set bson.D, ok func(*model.Run) bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(tenantID, id)
	if r == nil || !ok(r) {
		return false
	}
	m.apply(r, set)
	return true
}

// lease moves a queued run to one runner. A client that negotiates epochs gets
// the next one; another client cannot take over a fenced run.
func (m *memRuns) lease(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, name string, round int, at time.Time) (*model.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(tenantID, id)
	_, fenced := proto.LeaseEpoch(ctx)
	if r == nil || r.State != model.RunQueued || (!fenced && r.LeaseEpoch != 0) {
		return nil, runner.ErrRunNotFound
	}
	m.apply(r, bson.D{{Key: "state", Value: model.RunPreparing}, {Key: "runnerID", Value: runnerID}, {Key: "runnerName", Value: name}, {Key: "taskRound", Value: round},
		{Key: "updatedAt", Value: at}, {Key: "lastBeatAt", Value: at}, {Key: "confirmed", Value: false}})
	if fenced {
		r.LeaseEpoch++
	}
	return m.copyRun(r), nil
}

// writable is the lease fence of a runner's write.
func writable(ctx context.Context, r *model.Run) bool {
	epoch, _ := proto.LeaseEpoch(ctx)
	return epoch == r.LeaseEpoch && r.State != model.RunOffline &&
		(r.State == model.RunExited || !r.KeeperSession || (r.LastBeatAt != nil && r.LastBeatAt.After(utc.Now().Add(-model.ReadoptionTimeout))))
}

// updateByRunner writes a report on the runner's own live run while nothing
// moved the run since seen (nil: any state).
func (m *memRuns) updateByRunner(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, seen *model.Run, set bson.D) (*model.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(tenantID, id)
	if r == nil || r.RunnerID == nil || *r.RunnerID != runnerID {
		return nil, runner.ErrRunNotFound
	}
	v, _ := setValue(set, model.LastReportField)
	number, _ := v.(int64)
	_, delivers := setValue(set, "deliveries")
	issue, issued := setValue(set, "keeperIssue")
	session, named := setValue(set, "sessionID")
	switch {
	case number > 0 && r.LastReport >= number:
		return nil, runner.ErrRunMoved
	case !writable(ctx, r):
		return nil, runner.CheckLease(ctx, r)
	case !r.Live || (delivers && r.TaskStop):
		return nil, runner.ErrRunNotFound
	case seen != nil && (r.Moves != seen.Moves || r.State != seen.State || r.KeeperIssue != seen.KeeperIssue):
		return nil, runner.ErrRunMoved
	case issued && (!r.KeeperSession || r.CancelRequested || (named && session != r.SessionID) ||
		!slices.Contains([]string{model.RunPreparing, model.RunRunning, model.RunWaiting}, r.State)):
		return nil, runner.ErrRunNotFound
	}
	state, stated := setValue(set, "state")
	moved := seen != nil && ((stated && state != seen.State) || (issued && issue != seen.KeeperIssue))
	_, kept := setValue(set, model.KeptField)
	m.apply(r, withLive(set))
	if kept {
		r.LeaseEpoch++
	}
	if moved {
		r.Moves++
	}
	return m.copyRun(r), nil
}
