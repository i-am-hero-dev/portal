package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestReport_AUsageLimitFromItsStartToItsEnd(t *testing.T) {
	n := newNumbered(t, model.ModeAuto)
	say := func(until *time.Time) error {
		_, err := n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), &runner.Report{State: model.RunRunning, KeeperSession: true, SessionID: numberedSession, LimitUntil: until})
		return err
	}
	now := utc.Now()
	require.NoError(t, say(nil))
	require.Nil(t, n.stored().Limit)

	until := now.Add(3 * time.Hour)
	require.NoError(t, say(&until))
	first := n.stored()
	require.True(t, first.WaitsForLimit())
	require.WithinDuration(t, until, first.Limit.Until, time.Millisecond)
	require.False(t, first.Limit.Codex, "the Claude login")
	require.Nil(t, first.Limit.EndpointOf)
	n.report(0, model.RunPreparing, "") // a heartbeat
	require.NoError(t, say(&until))
	require.Equal(t, first.Limit, n.stored().Limit, "the wait began once")

	n.book.store.EXPECT().LimitWaits(mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" })).Return([]*model.Run{first}, nil).Once()
	waits, err := n.svc.LimitWaits(tenant.Set(n.ctx, "alice"))
	require.NoError(t, err)
	require.Equal(t, []*model.Run{first}, waits)

	late := now.Add(30 * 24 * time.Hour)
	require.ErrorIs(t, say(&late), runner.ErrBadRunReport)

	require.NoError(t, say(nil))
	require.NotNil(t, n.stored().Limit.EndedAt)

	// A run that ended keeps its wait: why it ended stays.
	far := now.Add(6 * 24 * time.Hour)
	require.NoError(t, say(&far))
	r := n.book.row(n.run.ID)
	r.State, r.Live = model.RunCleaned, false
	require.True(t, n.stored().EndedAtLimit())

	// A run that ended well opens the login for what began before it.
	later := &model.Run{TaskID: bson.NewObjectID(), TaskKey: "DEMO-2", TenantID: "alice", Mode: model.ModeAuto, Pipeline: model.DefaultPipeline, State: model.RunPreparing, RunnerID: &n.rn.ID, LeaseEpoch: 1, CreatedAt: now, UpdatedAt: now}
	n.book.add(later)
	began := n.book.row(later.ID).CreatedAt
	n.book.store.EXPECT().EndLoginLimit(mock.Anything, "alice", model.Login{RunnerID: n.rn.ID}, began, mock.MatchedBy(func(at time.Time) bool { return utc.Now().Sub(at).Abs() < time.Minute })).Return(nil).Once()
	zero := 0
	_, err = n.svc.Report(n.ctx, n.rn, later.ID.Hex(), &runner.Report{State: model.RunExited, ExitCode: &zero})
	require.NoError(t, err)
	require.True(t, n.stored().EndedAtLimit(), "why the first one ended stays")
}

// Work that is queued for any computer waits while the login of the one that asks is
// at its limit, also when it was queued before. It costs neither the run nor its time.
func TestLease_ALoginAtItsLimitGetsNoWork(t *testing.T) {
	n := newNumbered(t, model.ModeAuto)
	ctx := tenant.Set(n.ctx, "alice")
	tasks, available := svcmocks.NewTasks(t), svcmocks.NewAvailability(t)
	tasks.EXPECT().GetByID(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) (*taskmodel.Task, error) {
		oid, err := bson.ObjectIDFromHex(id)
		return &taskmodel.Task{ID: oid, Key: "DEMO-1", ProjectID: oid, Tags: []taskmodel.TagPair{{Key: "agent"}}}, err
	})
	available.EXPECT().Available(mock.Anything, mock.Anything).Return(true, nil)
	svc, _ := reportedRuns(t, n.book, tasks, available)
	n.rn.OwnerID, n.rn.Name, n.rn.Status.Danger = "carol", "laptop", true
	n.rn.Status.Modes, n.rn.Status.Orchestrates = []string{model.ModeAuto}, true
	other := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice", Name: "studio"}
	queueOf(n.book, n.rn, other)

	old := utc.Now().Add(-9 * time.Minute)
	queue := func(change func(*model.Run)) *model.Run {
		r := &model.Run{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", TenantID: "alice", OwnerID: "alice", Mode: model.ModeAuto, Pipeline: model.DefaultPipeline, State: model.RunQueued, CreatedAt: old, UpdatedAt: old}
		change(r)
		n.book.add(r)
		old = old.Add(time.Second)
		return r
	}
	byAgent := queue(func(r *model.Run) { r.ByAgent = true })
	scheduled := queue(func(r *model.Run) { r.Scheduled = true })

	until := utc.Now().Add(72 * time.Hour)
	_, err := n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), &runner.Report{State: model.RunRunning, KeeperSession: true, SessionID: numberedSession, LimitUntil: &until})
	require.NoError(t, err)
	lease := func(rn *model.Runner) *model.Run {
		t.Helper()
		r, lerr := svc.Lease(ctx, rn, 0, false)
		if errors.Is(lerr, runner.ErrRunNotFound) {
			return nil
		}
		require.NoError(t, lerr)
		return r
	}
	require.Nil(t, lease(n.rn))
	for _, r := range []*model.Run{byAgent, scheduled} {
		got := n.book.row(r.ID)
		require.Equal(t, model.RunQueued, got.State)
		require.True(t, got.HeldAtLimit(utc.Now()))
		require.WithinDuration(t, until, got.QueuedSince(), time.Millisecond)
	}

	person := queue(func(*model.Run) {})
	got := lease(n.rn)
	require.NotNil(t, got, "a person's own start goes through")
	require.Equal(t, person.ID, got.ID)

	got = lease(other)
	require.NotNil(t, got, "another computer has another login")
	require.Equal(t, byAgent.ID, got.ID)

	n.book.apply(n.book.row(n.run.ID), bson.D{{Key: model.LimitEndedAtField, Value: utc.Now()}})
	got = lease(n.rn)
	require.NotNil(t, got, "the login is free before the time that was noted")
	require.Equal(t, scheduled.ID, got.ID)
}
