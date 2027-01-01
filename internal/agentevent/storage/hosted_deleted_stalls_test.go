//go:build integration

package storage_test

import (
	"cmp"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/service"
	stalls "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/runner/model"
	store "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

// A run of a deleted task says nothing, unless its stop fails or is ignored: the process runs on.
func TestHostedStalls_DeletedTask(t *testing.T) {
	ctx := t.Context()
	ses := dockermongo.SharedSession(t, "hosted_deleted")
	require.NoError(t, stalls.NewStallStorage(ses).EnsureIndexes(ctx))
	now := utc.Now()
	rn := &model.Runner{TenantID: "tenant", LastSeenAt: &now}
	require.NoError(t, store.NewMongoStorage(ses).Create(ctx, rn))

	stuck := model.HostedState{Started: now, Seq: 1, Episode: 1}
	for name, tc := range map[string]struct {
		run model.Run
		// told: the push goes out although the task is deleted.
		told bool
		// late: what is told when the run is still there minutes later.
		late string
		// silent: not told for a task that is kept either.
		silent bool
	}{
		"stuck keeper session":   {run: model.Run{KeeperSession: true, Hosted: stuck}, late: "does not react to the stop"},
		"stuck other session":    {run: model.Run{Hosted: stuck}, late: "does not react to the stop"},
		"stuck, being cancelled": {run: model.Run{KeeperSession: true, Hosted: stuck, CancelRequested: true}, silent: true},
		"needs a retry":          {run: model.Run{KeeperSession: true, KeeperIssue: model.KeeperLost}},
		"failed":                 {run: model.Run{State: model.RunFailed, KeeperIssue: model.KeeperMissing}},
		"cannot be stopped":      {run: model.Run{KeeperSession: true, StopFailures: model.StopFailuresShown}, told: true},
	} {
		for _, when := range []string{"kept", "deleted before the episode", "deleted before the push"} {
			t.Run(name+"/"+when, func(t *testing.T) {
				r := tc.run
				r.TenantID, r.OwnerID, r.RunnerID, r.State = rn.TenantID, "bob", &rn.ID, cmp.Or(r.State, model.RunRunning)
				r.TaskID, r.TaskKey, r.LeaseEpoch, r.LastBeatAt = bson.NewObjectID(), "DEMO-1", 1, &now
				require.NoError(t, store.NewRunStorage(ses).Create(ctx, &r))
				if r.State == model.RunFailed {
					_, setErr := ses.Collection("agent_runs").UpdateByID(ctx, r.ID, bson.M{"$set": bson.M{model.KeeperNoticeField: true}})
					require.NoError(t, setErr)
				}
				t.Cleanup(func() {
					_, delErr := ses.Collection("agent_runs").DeleteOne(context.Background(), bson.M{"_id": r.ID})
					require.NoError(t, delErr)
				})
				tasks := ses.Collection("tasks")
				_, err := tasks.InsertOne(ctx, bson.M{"_id": r.TaskID, "tenantID": rn.TenantID, "status": "in_progress"})
				require.NoError(t, err)
				remove := func() {
					_, delErr := tasks.UpdateByID(ctx, r.TaskID, bson.M{"$set": bson.M{"deletedAt": now}})
					require.NoError(t, delErr)
				}
				push := &pushes{}
				sweep := func(at time.Time) {
					_, sweepErr := ses.Collection("runners").UpdateByID(ctx, rn.ID, bson.M{"$set": bson.M{"lastSeenAt": at}})
					require.NoError(t, sweepErr)
					w, sweepErr := service.NewWatchdog(service.WatchdogConfig{Hosted: store.NewSessionStore(ses).HostedStalls, Stalls: stalls.NewStallStorage(ses), Thresholds: fixedThresholds(t), Owners: oneOwner(t), Push: push.mock(t), Log: zap.NewNop(), Now: func() time.Time { return at }})
					require.NoError(t, sweepErr)
					_, sweepErr = w.Sweep(ctx)
					require.NoError(t, sweepErr)
				}

				if when == "deleted before the episode" {
					remove()
				}
				// No device takes the first push, so the episode waits for a retry.
				sweep(now)
				if when == "deleted before the push" {
					require.Equal(t, tc.silent, push.calls == 0, "an episode is open")
					remove()
				}
				push.devices = 1
				sweep(now.Add(2 * time.Minute))

				want := 0
				if tc.told || when == "kept" && !tc.silent {
					want = 1
				}
				require.Len(t, push.sent, want)
				open, err := ses.Collection("agent_stalls").CountDocuments(ctx, bson.M{"runID": r.ID, "closedAt": nil})
				require.NoError(t, err)
				require.EqualValues(t, want, open, "open episodes")
				if r.State == model.RunFailed {
					rows, err := store.NewSessionStore(ses).HostedStalls(ctx, now, nil)
					require.NoError(t, err)
					require.Empty(t, rows)
					n, err := ses.Collection("agent_runs").CountDocuments(ctx, bson.M{"_id": r.ID, model.KeeperNoticeField: true})
					require.NoError(t, err)
					require.Zero(t, n, "the next sweep does not read it again")
				}
				if when == "kept" {
					return
				}
				if tc.late != "" {
					want++
				}
				for range 2 {
					sweep(now.Add(model.StopIgnoredAfter))
				}
				require.Len(t, push.sent, want, "told once")
				if tc.late != "" {
					require.Contains(t, push.sent[0].Body, tc.late)
				}
			})
		}
	}
}
