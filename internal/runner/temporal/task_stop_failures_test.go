package temporal

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/temporalzap"
	"iamhero.dev/pkg/utc"
)

// runCheck runs one check as an activity: its logger exists only there. log
// is the worker's logger, nil when the test does not read it.
func runCheck(t *testing.T, a *Activities, r *model.Run, log *zap.Logger) CheckResult {
	t.Helper()
	var s testsuite.WorkflowTestSuite
	if log != nil {
		s.SetLogger(temporalzap.New(log))
	}
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(a.Check)
	val, err := env.ExecuteActivity(a.Check, Input{TenantID: r.TenantID, RunID: r.ID.Hex()})
	require.NoError(t, err)
	var res CheckResult
	require.NoError(t, val.Get(&res))
	return res
}

type countingPublisher struct{ events int }

func (p *countingPublisher) Publish(context.Context, *eventmodel.Event) error {
	p.events++
	return nil
}

func TestCheck_RepeatedStopFailureIsLoggedAndShown(t *testing.T) {
	beat := utc.Now()
	r := &model.Run{ID: bson.NewObjectID(), TenantID: "demo", TaskKey: "DEMO-1", KeeperSession: true, State: model.RunRunning, LastBeatAt: &beat}
	broken := true // the stop fails until this is cleared
	store := &stopStore{broken: func() bool { return broken }}
	pub := &countingPublisher{}
	a := NewActivities(store.of(t, r), nil)
	a.SetPublisher(pub)
	core, logs := observer.New(zap.WarnLevel)

	for i := 1; i <= model.StopFailuresShown+1; i++ {
		require.False(t, runCheck(t, a, r, zap.New(core)).Over)
		require.Equal(t, i >= model.StopFailuresShown, r.StopStuck(), "after %d failures", i)
		lines := logs.FilterMessage("task stop failed, the next run check tries again").All()
		require.Len(t, lines, i, "every failure is in the waiter log")
		fields := lines[i-1].ContextMap()
		require.Equal(t, r.ID.Hex(), fields["run"])
		require.Equal(t, "DEMO-1", fields["task"])
		require.EqualValues(t, i, fields["attempt"])
		require.Contains(t, fields["error"], "task lookup unavailable")
	}
	require.Equal(t, 1, pub.events, "open pages update once, when the problem appears")

	broken = false
	runCheck(t, a, r, nil)
	require.Zero(t, r.StopFailures, "a check that works ends the streak")
	require.Equal(t, 2, pub.events, "and open pages drop the problem")
}
