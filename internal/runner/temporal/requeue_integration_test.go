//go:build integration

package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

type revoked struct{ runs []string }

func (r *revoked) RevokeRun(_ context.Context, _, runID string, _ time.Time) error {
	r.runs = append(r.runs, runID)
	return nil
}

func TestCheck_RequeuesAnUnconfirmedLease(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_requeue")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	runs := storage.NewRunStorage(ses)
	require.NoError(t, runs.EnsureIndexes(context.Background()))
	ctx := context.Background()

	now := time.Now().UTC()
	r := &model.Run{TenantID: "t", TaskID: bson.NewObjectID(), TaskKey: "HERO-1", Mode: model.ModeAuto, State: model.RunQueued, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, runs.Create(ctx, r))
	runner := bson.NewObjectID()
	_, err = runs.Lease(ctx, "t", r.ID, runner, "mac", now)
	require.NoError(t, err)
	require.NoError(t, runs.Set(ctx, "t", r.ID, bson.D{{Key: "tokenState", Value: model.TokenIssued}}))

	tokens := &revoked{}
	a := NewActivities(runs, tokens)
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivityWithOptions(a.Check, activityOpts())
	check := func() (CheckResult, error) {
		v, eerr := env.ExecuteActivity(CheckActivityName, Input{TenantID: "t", RunID: r.ID.Hex()})
		if eerr != nil {
			return CheckResult{}, eerr
		}
		var out CheckResult
		return out, v.Get(&out)
	}
	a.timeFn = func() time.Time { return now.Add(10 * time.Second) }
	res, err := check()
	require.NoError(t, err)
	require.False(t, res.Over)
	got, err := runs.Get(ctx, "t", r.ID)
	require.NoError(t, err)
	require.Equal(t, model.RunPreparing, got.State, "within 20 s the lease stands")

	a.timeFn = func() time.Time { return now.Add(25 * time.Second) }
	res, err = check()
	require.NoError(t, err)
	require.False(t, res.Over, "still live: queued again")
	got, err = runs.Get(ctx, "t", r.ID)
	require.NoError(t, err)
	require.Equal(t, model.RunQueued, got.State)
	require.Nil(t, got.RunnerID)
	require.Contains(t, got.Reason, "mac took it but never answered")
	require.Equal(t, []string{r.ID.Hex()}, tokens.runs, "the orphaned token is revoked")

	_, err = runs.UpdateByRunner(ctx, "t", r.ID, runner, bson.D{{Key: "state", Value: model.RunRunning}})
	require.Error(t, err, "a late report of the old runner no longer matches")

	// A confirmed lease is never requeued, only failed by the 90 s rule.
	_, err = runs.Lease(ctx, "t", r.ID, runner, "mac", now)
	require.NoError(t, err)
	_, err = runs.UpdateByRunner(ctx, "t", r.ID, runner, bson.D{{Key: "state", Value: model.RunPreparing}, {Key: "confirmed", Value: true}})
	require.NoError(t, err)
	a.timeFn = func() time.Time { return now.Add(60 * time.Second) }
	_, err = check()
	require.NoError(t, err)
	got, err = runs.Get(ctx, "t", r.ID)
	require.NoError(t, err)
	require.Equal(t, model.RunPreparing, got.State)

	// The race of the review (HERO-180): the check read an unconfirmed
	// lease, the runner's first report landed before the requeue — the
	// requeue must not happen.
	r2 := &model.Run{TenantID: "t", TaskID: bson.NewObjectID(), TaskKey: "HERO-2", Mode: model.ModeAuto, State: model.RunQueued, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, runs.Create(ctx, r2))
	leased, err := runs.Lease(ctx, "t", r2.ID, runner, "mac", now)
	require.NoError(t, err)
	_, err = runs.UpdateByRunner(ctx, "t", r2.ID, runner, bson.D{{Key: "confirmed", Value: true}})
	require.NoError(t, err)
	before := len(tokens.runs)
	require.NoError(t, a.requeue(ctx, Input{TenantID: "t", RunID: r2.ID.Hex()}, r2.ID, leased))
	got, err = runs.Get(ctx, "t", r2.ID)
	require.NoError(t, err)
	require.Equal(t, model.RunPreparing, got.State, "a lease confirmed meanwhile stays")
	require.Len(t, tokens.runs, before, "and its token is not revoked")
}
