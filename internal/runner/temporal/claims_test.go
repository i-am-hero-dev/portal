package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/model"
)

// deadRuns fails a live run like the Mongo storage (SetIfLive).
type deadRuns struct {
	fakeRuns
	failed bool
}

func (d *deadRuns) SetIfLive(context.Context, string, bson.ObjectID, bson.D) (bool, error) {
	d.failed = true
	return true, nil
}

type releases struct{ runs []string }

func (r *releases) ReleaseRunClaims(_ context.Context, run *model.Run) error {
	r.runs = append(r.runs, run.ID.Hex())
	return nil
}

// HERO-288 review: an auto run failed by its deadline (the runner went
// quiet) frees its claims, as a run ended through the hub does.
func TestCheck_DeadlineFailFreesClaims(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	run := &model.Run{ID: bson.NewObjectID(), TenantID: "t", TaskKey: "HERO-9", Mode: model.ModeAuto,
		State: model.RunRunning, LastBeatAt: &old, UpdatedAt: old, CreatedAt: old}
	runs := &deadRuns{fakeRuns: fakeRuns{run: run}}
	rel := &releases{}
	a := &Activities{runs: runs, timeFn: time.Now}
	a.SetClaimReleaser(rel)

	var s testsuite.WorkflowTestSuite
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(a.Check)
	val, err := env.ExecuteActivity(a.Check, Input{TenantID: "t", RunID: run.ID.Hex()})
	require.NoError(t, err)
	var res CheckResult
	require.NoError(t, val.Get(&res))
	require.True(t, res.Over, "the run is over its deadline")
	require.True(t, runs.failed)
	require.Equal(t, []string{run.ID.Hex()}, rel.runs)
}
