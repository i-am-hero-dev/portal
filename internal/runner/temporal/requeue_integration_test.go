//go:build integration

package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	temporalmocks "iamhero.dev/internal/runner/temporal/mocks"
)

func TestCheck_RequeuesAnUnconfirmedLease(t *testing.T) {
	now := time.Now().UTC()
	runner := bson.NewObjectID()
	id := bson.NewObjectID()
	leased := &model.Run{ID: id, TenantID: "t", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", Mode: model.ModeAuto,
		State: model.RunPreparing, RunnerID: &runner, RunnerName: "mac", LastBeatAt: &now,
		TokenState: model.TokenIssued, CreatedAt: now, UpdatedAt: now}
	runs := mocks.NewRunStorage(t)
	tokens := temporalmocks.NewTokenRevoker(t)
	a := NewActivities(runs, tokens)
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivityWithOptions(a.Check, activityOpts())
	// check runs the activity at the given time on the run as the storage returns it.
	check := func(after time.Duration, stored model.Run) CheckResult {
		t.Helper()
		a.timeFn = func() time.Time { return now.Add(after) }
		runs.EXPECT().Get(mock.Anything, "t", id).Return(&stored, nil).Once()
		v, err := env.ExecuteActivity(CheckActivityName, Input{TenantID: "t", RunID: id.Hex()})
		require.NoError(t, err)
		var out CheckResult
		require.NoError(t, v.Get(&out))
		return out
	}

	// Within 20 s the lease stands: nothing is written (the mocks expect no write).
	require.False(t, check(10*time.Second, *leased).Over)

	var set bson.D
	runs.EXPECT().RequeueIfUnconfirmed(mock.Anything, "t", id, &runner, int64(0), mock.Anything).
		Run(func(_ context.Context, _ string, _ bson.ObjectID, _ *bson.ObjectID, _ int64, s bson.D) { set = s }).
		Return(true, nil).Once()
	tokens.EXPECT().RevokeRun(mock.Anything, "t", id.Hex(), now.Add(25*time.Second)).Return(nil).Once()
	require.False(t, check(25*time.Second, *leased).Over, "still live: queued again")
	require.Equal(t, bson.D{
		{Key: "state", Value: model.RunQueued},
		{Key: "runnerID", Value: nil},
		{Key: "runnerName", Value: ""},
		{Key: "lastBeatAt", Value: nil},
		{Key: "tokenState", Value: ""},
		{Key: "updatedAt", Value: now.Add(25 * time.Second)},
		{Key: "reason", Value: "requeued: mac took it but never answered"},
	}, set)

	// A confirmed lease is never requeued, only failed by the 90 s rule.
	confirmed := *leased
	confirmed.Confirmed = true
	require.False(t, check(60*time.Second, confirmed).Over)

	// The check read an unconfirmed lease, the runner's first report landed
	// before the requeue: the storage refuses it and the token is not revoked.
	runs.EXPECT().RequeueIfUnconfirmed(mock.Anything, "t", id, &runner, int64(0), mock.Anything).Return(false, nil).Once()
	require.NoError(t, a.requeue(context.Background(), Input{TenantID: "t", RunID: id.Hex()}, id, leased))
	tokens.AssertNumberOfCalls(t, "RevokeRun", 1)
}
