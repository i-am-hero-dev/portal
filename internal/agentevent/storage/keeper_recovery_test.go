//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/service"
	stalls "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/runner"
	runnermocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	runs "iamhero.dev/internal/runner/service"
	runsmocks "iamhero.dev/internal/runner/service/mocks"
	store "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestKeeperRecoveryNotifications(t *testing.T) {
	ctx := proto.WithLeaseEpoch(t.Context(), 7)
	ses := dockermongo.SharedSession(t, "recovery")
	now := utc.Now()
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "tenant", LastSeenAt: &now}
	require.NoError(t, store.NewMongoStorage(ses).Create(ctx, rn))
	repo := store.NewRunStorage(ses)
	r := &model.Run{TenantID: rn.TenantID, RunnerID: &rn.ID, State: model.RunRunning, TaskID: bson.NewObjectID(), TaskKey: "T-1", LeaseEpoch: 7, LastBeatAt: &now, KeeperSession: true, SessionID: "f17bb112-5b27-4764-973b-9ced8fb45182"}
	require.NoError(t, repo.Create(ctx, r))
	require.NoError(t, store.NewSessionStore(ses).EnsureIndexes(ctx))
	require.NoError(t, stalls.NewStallStorage(ses).EnsureIndexes(ctx))
	workflows := runnermocks.NewWorkflows(t)
	workflows.EXPECT().Signal(mock.Anything, mock.Anything).Return(nil)
	svc, err := runs.NewRuns(runs.RunConfig{Runs: repo, Workflows: workflows, Tasks: runsmocks.NewTasks(t), Available: runsmocks.NewAvailability(t), Log: zap.NewNop()})
	require.NoError(t, err)
	report := func(c context.Context, issue string) (*model.Run, error) {
		return svc.Report(c, rn, r.ID.Hex(), &runner.Report{KeeperIssue: issue, KeeperSession: true, SessionID: r.SessionID, State: model.RunPreparing})
	}
	_, err = report(proto.WithLeaseEpoch(ctx, 6), model.KeeperMissing)
	require.ErrorIs(t, err, runner.ErrStaleEpoch)
	push := &pushes{devices: 1}
	sweep := func() {
		wd, buildErr := service.NewWatchdog(service.WatchdogConfig{Hosted: store.NewSessionStore(ses).HostedStalls, Stalls: stalls.NewStallStorage(ses), Thresholds: fixedThresholds(t), Owners: oneOwner(t), Push: push.mock(t), Log: zap.NewNop()})
		require.NoError(t, buildErr)
		_, sweepErr := wd.Sweep(ctx)
		require.NoError(t, sweepErr)
	}
	for range 3 {
		held, reportErr := report(ctx, model.KeeperLost)
		require.NoError(t, reportErr)
		require.Equal(t, "needs you: Retry", held.RecoveryLabel())
		require.True(t, held.Live)
		require.Contains(t, held.Reason, "lost contact with the agent")
		sweep()
	}
	require.Len(t, push.sent, 1)
	require.Contains(t, push.sent[0].Body, "needs you: Retry")
	failed, err := report(ctx, model.KeeperMissing)
	require.NoError(t, err)
	require.Equal(t, model.RunFailed, failed.State)
	require.False(t, failed.Live)
	require.Contains(t, failed.Reason, "folder")
	ack, err := report(ctx, model.KeeperMissing)
	require.NoError(t, err)
	require.Equal(t, model.RunFailed, ack.State)
	sweep()
	sweep()
	rows, err := store.NewSessionStore(ses).HostedStalls(ctx, now, nil)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Len(t, push.sent, 2)
	require.Contains(t, push.sent[1].Body, "failed")
	require.NotEqual(t, push.sent[0].Tag, push.sent[1].Tag)
	// After a long outage the hub fences the old process even if the runner never reports back.
	r.ID = bson.NewObjectID()
	r.TaskID = bson.NewObjectID()
	require.NoError(t, repo.Create(ctx, r))
	expired, err := repo.ExpireKeeper(ctx, r, now.Add(2*time.Minute))
	require.NoError(t, err)
	require.True(t, expired)
	_, err = report(ctx, model.KeeperLost)
	require.ErrorIs(t, err, runner.ErrStaleEpoch)
	sweep()
	sweep()
	require.Len(t, push.sent, 3)
	require.Contains(t, push.sent[2].Body, "cannot continue")
	// A stop that keeps failing is pushed once, at the threshold, though the run is stopping.
	r.ID, r.TaskID, r.CancelRequested = bson.NewObjectID(), bson.NewObjectID(), true
	require.NoError(t, repo.Create(ctx, r))
	for n := 1; n <= model.StopFailuresShown+1; n++ {
		require.NoError(t, repo.Set(ctx, r.TenantID, r.ID, bson.D{{Key: model.StopFailuresField, Value: n}}))
		sweep()
		require.Len(t, push.sent, 3+min(n/model.StopFailuresShown, 1))
	}
	require.Contains(t, push.sent[3].Body, "stop failing")
}
