//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestEndIgnoredStop(t *testing.T) {
	db := dockermongo.OwnDatabase(t)
	runs, cmds := NewRunStorage(db), NewSessionStore(db)
	ctx := proto.WithLeaseEpoch(t.Context(), 3)
	stopped := func(t *testing.T) *model.Run {
		now, runner := utc.Now(), bson.NewObjectID()
		r := &model.Run{ID: bson.NewObjectID(), RunnerID: &runner, TaskID: bson.NewObjectID(), TenantID: "tenant", State: model.RunRunning, KeeperSession: true, LeaseEpoch: 3, SessionID: "session", LastBeatAt: &now}
		require.NoError(t, runs.Create(ctx, r))
		_, err := cmds.Commands(ctx, r, &proto.CommandRequest{Op: proto.CommandOpen, Keeper: "keeper"})
		require.NoError(t, err)
		_, err = cmds.Commands(ctx, r, &proto.CommandRequest{Op: proto.CommandNext})
		require.NoError(t, err)
		r, err = runs.StopHostedTask(ctx, r.TenantID, r.TaskID)
		require.NoError(t, err)
		require.False(t, r.CancelRequested)
		require.NotNil(t, r.TaskStopAt)
		return r
	}
	cancelled := func(t *testing.T, r *model.Run) bool {
		got, err := runs.Get(ctx, "tenant", r.ID)
		require.NoError(t, err)
		return got.CancelRequested
	}

	t.Run("only after the limit", func(t *testing.T) {
		r := stopped(t)
		early := r.TaskStopAt.Add(model.InterruptLimit - time.Second)
		require.False(t, r.InterruptIgnored(early))
		ended, err := runs.EndIgnoredStop(ctx, r, early)
		require.NoError(t, err)
		require.False(t, ended)
		next, err := cmds.Commands(ctx, r, &proto.CommandRequest{Op: proto.CommandNext})
		require.NoError(t, err)
		require.Equal(t, proto.CommandInterrupt, next.Command.Kind)
		require.False(t, cancelled(t, r))

		late := r.TaskStopAt.Add(model.InterruptLimit)
		r.LastBeatAt = &late
		require.True(t, r.InterruptIgnored(late))
		other := *r
		other.TenantID = "other"
		ended, err = runs.EndIgnoredStop(ctx, &other, late)
		require.NoError(t, err)
		require.False(t, ended)
		ended, err = runs.EndIgnoredStop(ctx, r, late)
		require.NoError(t, err)
		require.True(t, ended)
		require.True(t, cancelled(t, r))
	})
	t.Run("a machine that is gone", func(t *testing.T) {
		r := stopped(t)
		late := r.TaskStopAt.Add(2 * model.InterruptLimit)
		require.False(t, r.InterruptIgnored(late), "not heard from since the limit")
		require.NoError(t, runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: "state", Value: model.RunOffline}}))
		ended, err := runs.EndIgnoredStop(ctx, r, late)
		require.NoError(t, err)
		require.False(t, ended)
		require.False(t, cancelled(t, r))
	})
	t.Run("a run that is not stopped", func(t *testing.T) {
		r := &model.Run{ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), TenantID: "tenant", State: model.RunRunning, KeeperSession: true}
		require.NoError(t, runs.Create(ctx, r))
		require.False(t, r.InterruptIgnored(utc.Now()))
		ended, err := runs.EndIgnoredStop(ctx, r, utc.Now().Add(time.Hour))
		require.NoError(t, err)
		require.False(t, ended)
	})
}

// The owner hears of a stop only when ending the process did not work either.
func TestHostedStalls_StopNotEnded(t *testing.T) {
	db := dockermongo.OwnDatabase(t)
	runs, cmds := NewRunStorage(db), NewSessionStore(db)
	at := utc.Now()
	for name, tc := range map[string]struct {
		state  string
		cancel bool
		after  time.Duration
		told   bool
	}{
		"still runs":           {model.RunRunning, true, model.StopIgnoredAfter, true},
		"has time to end":      {model.RunRunning, true, model.StopIgnoredAfter - time.Second, false},
		"ended, being cleaned": {model.RunExited, true, model.StopIgnoredAfter, false},
		"machine is gone":      {model.RunOffline, true, model.StopIgnoredAfter, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := &model.Run{ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", TenantID: "tenant", State: tc.state, KeeperSession: true, TaskStop: true, TaskStopAt: &at, CancelRequested: tc.cancel}
			require.NoError(t, runs.Create(t.Context(), r))
			defer func() {
				_, delErr := db.Collection("agent_runs").DeleteOne(t.Context(), bson.M{"_id": r.ID})
				require.NoError(t, delErr)
			}()
			rows, err := cmds.HostedStalls(t.Context(), at.Add(tc.after), nil)
			require.NoError(t, err)
			if !tc.told {
				require.Empty(t, rows)
				return
			}
			require.Len(t, rows, 1)
			require.Equal(t, "stop:"+r.ID.Hex(), rows[0].SessionID)
			require.Contains(t, rows[0].Recovery, model.StopNotEndedReason)
		})
	}
}
