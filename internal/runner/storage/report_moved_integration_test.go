//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

const movedSession = "11111111-2222-3333-4444-555555555555"

// hostedRun is a running hosted session of alice under lease 1.
func hostedRun(t *testing.T) (context.Context, *storage.RunStorage, *storage.SessionStore, *model.Run) {
	t.Helper()
	ctx, db, runs, r := hostedRunOn(t)
	return ctx, runs, storage.NewSessionStore(db), r
}

// hostedRunOn is hostedRun with its database.
func hostedRunOn(t *testing.T) (context.Context, *mg.Session, *storage.RunStorage, *model.Run) {
	t.Helper()
	db := dockermongo.OwnDatabase(t)
	runs, ctx, now, machine := storage.NewRunStorage(db), proto.WithLeaseEpoch(context.Background(), 1), utc.Now(), bson.NewObjectID()
	r := &model.Run{TaskID: bson.NewObjectID(), TenantID: "alice", Mode: model.ModeAuto, RunnerID: &machine, LeaseEpoch: 1, KeeperSession: true, SessionID: movedSession, LastBeatAt: &now, State: model.RunRunning}
	require.NoError(t, runs.Create(ctx, r))
	return ctx, db, runs, r
}

// A report that was judged on a run which has moved meanwhile writes nothing.
func TestRunStorage_ReportByRunner_OnlyOnTheRunItWasJudgedOn(t *testing.T) {
	ctx, runs, _, r := hostedRun(t)
	report := func(seen model.Run, state string, more ...bson.E) (*model.Run, error) {
		return runs.ReportByRunner(ctx, &seen, *r.RunnerID, append(bson.D{{Key: "state", Value: state}}, more...))
	}
	number := func(n int64) bson.E { return bson.E{Key: model.LastReportField, Value: n} }
	seen := *r

	got, err := report(seen, model.RunExited, number(11))
	require.NoError(t, err)
	require.Equal(t, int64(1), got.Moves)
	for name, stale := range map[string]func() (*model.Run, error){
		"the state moved": func() (*model.Run, error) { return report(seen, model.RunRunning) },
		"it went and came back": func() (*model.Run, error) {
			back := *got
			back.Moves = 0
			return report(back, model.RunCleaned)
		},
		"a newer number is stored": func() (*model.Run, error) { return report(*got, model.RunCleaned, number(11)) },
	} {
		_, err = stale()
		require.ErrorIs(t, err, runner.ErrRunMoved, name)
	}
	stored, err := runs.Get(ctx, "alice", r.ID)
	require.NoError(t, err)
	assert.Equal(t, model.RunExited, stored.State)

	require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: "keeperIssue", Value: model.KeeperBlocked}}))
	_, err = report(*got, model.RunCleaned, number(12))
	require.ErrorIs(t, err, runner.ErrRunMoved, "the keeper issue changed")
	cleaned := *got
	cleaned.KeeperIssue = model.KeeperBlocked
	_, err = report(cleaned, model.RunCleaned, number(12))
	require.NoError(t, err)
	_, err = report(*stored, model.RunCleaned, number(13))
	require.ErrorIs(t, err, runner.ErrRunNotFound, "a run that is over takes no report")
}

// The retry that brings the agent back clears the loss in the same write, and
// counts it, so that a report judged before it is judged again.
func TestSessionStore_ARetryClearsTheLoss(t *testing.T) {
	ctx, runs, sessions, r := hostedRun(t)
	command := func(q proto.CommandRequest) {
		t.Helper()
		_, err := sessions.Commands(ctx, r, &q)
		require.NoError(t, err, q.Op)
	}
	command(proto.CommandRequest{Op: proto.CommandOpen, Keeper: "first"})
	lost, err := runs.ReportByRunner(ctx, r, *r.RunnerID, bson.D{{Key: "state", Value: model.RunPreparing}, {Key: "keeperIssue", Value: model.KeeperLost}, {Key: "sessionID", Value: movedSession}})
	require.NoError(t, err)
	require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: "state", Value: model.RunRunning}}))
	command(proto.CommandRequest{Op: proto.CommandEnqueue, ID: "retry-1", Kind: proto.CommandRetry, Expires: utc.Now().Add(time.Minute)})
	command(proto.CommandRequest{Op: proto.CommandNext, Keeper: "first"})
	command(proto.CommandRequest{Op: proto.CommandResume, ID: "retry-1", Keeper: "second"})
	got, err := runs.Get(ctx, "alice", r.ID)
	require.NoError(t, err)
	assert.Empty(t, got.KeeperIssue)
	assert.Equal(t, 1, got.KeeperRetries)
	assert.Equal(t, lost.Moves+1, got.Moves)
}
