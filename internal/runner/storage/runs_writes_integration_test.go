//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Each conditional write changes a run only while its condition holds.
func TestRunStorage_ConditionalWrites(t *testing.T) {
	runs, ctx, now := runsOnOwnDatabase(t), context.Background(), utc.Now()
	r, me := queuedRun(now), bson.NewObjectID()
	require.NoError(t, runs.Create(ctx, r))
	reason := func(s string) bson.D { return bson.D{{Key: "reason", Value: s}} }

	ok, err := runs.SetIfQueued(ctx, "bob", r.ID, reason("theirs"))
	require.NoError(t, err)
	require.False(t, ok, "another tenant")
	ok, err = runs.SetIfQueued(ctx, "alice", r.ID, reason("queued"))
	require.NoError(t, err)
	require.True(t, ok)
	_, err = runs.Lease(ctx, "alice", r.ID, me, "studio", 0, now)
	require.NoError(t, err)
	_, err = runs.Lease(ctx, "alice", r.ID, bson.NewObjectID(), "laptop", 0, now)
	require.ErrorIs(t, err, runner.ErrRunNotFound, "leased once")
	ok, err = runs.SetIfQueued(ctx, "alice", r.ID, reason("late"))
	require.NoError(t, err)
	require.False(t, ok)

	_, err = runs.UpdateByRunner(ctx, "alice", r.ID, bson.NewObjectID(), reason("not mine"))
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	seen, err := runs.UpdateByRunner(ctx, "alice", r.ID, me, bson.D{{Key: model.LastReportField, Value: int64(5)}, {Key: "state", Value: model.RunRunning}})
	require.NoError(t, err)
	_, err = runs.UpdateByRunner(ctx, "alice", r.ID, me, bson.D{{Key: model.LastReportField, Value: int64(5)}})
	require.ErrorIs(t, err, runner.ErrRunMoved, "a report that was applied")
	require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: "state", Value: model.RunWaiting}}))
	_, err = runs.ReportByRunner(ctx, seen, me, reason("stale"))
	require.ErrorIs(t, err, runner.ErrRunMoved, "moved since it was read")

	ok, err = runs.StopLive(ctx, "alice", r.ID, now)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = runs.SetIfLive(ctx, "alice", r.ID, bson.D{{Key: "state", Value: model.RunFailed}})
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = runs.SetIfLive(ctx, "alice", r.ID, reason("after the end"))
	require.NoError(t, err)
	require.False(t, ok, "a changed state ended the live run")
	_, err = runs.UpdateByRunner(ctx, "alice", r.ID, me, reason("after the end"))
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	ok, err = runs.StopLive(ctx, "alice", r.ID, now)
	require.NoError(t, err)
	require.False(t, ok)
}

// The lists of a run, the runs of a machine and the mark of secrets.
func TestRunStorage_ListsMachineAndSecrets(t *testing.T) {
	runs, ctx, now := runsOnOwnDatabase(t), tenant.Set(context.Background(), "alice"), utc.Now()
	r, me := queuedRun(now), bson.NewObjectID()
	r.PinnedRunnerID = &me
	require.NoError(t, runs.Create(ctx, r))

	for name, want := range map[string]bool{"a": true, "b": true} {
		ok, err := runs.PushCapped(ctx, "alice", r.ID, "repos", name, 2)
		require.NoError(t, err)
		require.Equal(t, want, ok)
	}
	ok, err := runs.PushCapped(ctx, "alice", r.ID, "repos", "c", 2)
	require.NoError(t, err)
	require.False(t, ok, "the list is full")
	require.NoError(t, runs.ReplaceInList(ctx, "alice", r.ID, "repos", "a", "a-1"))
	require.NoError(t, runs.Pull(ctx, "alice", r.ID, "repos", "b"))
	require.NoError(t, runs.Push(ctx, "alice", r.ID, "repos", "d"))
	require.NoError(t, runs.Push(ctx, "bob", r.ID, "repos", "theirs"))
	got, err := runs.Get(ctx, "alice", r.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"a-1", "d"}, got.Repos)

	live, err := runs.LiveByRunner(ctx, me)
	require.NoError(t, err)
	require.Len(t, live, 1, "a queued run that is pinned to it counts")

	require.NoError(t, runs.MarkHadSecrets(ctx, "alice", r.ID))
	for who, want := range map[string]bool{"alice": true, "bob": false} {
		had, herr := runs.TaskHadSecrets(ctx, who, r.TaskID)
		require.NoError(t, herr)
		require.Equal(t, want, had, who)
	}
}
