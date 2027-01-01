package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"
	"go.uber.org/zap"

	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/runner"
	runnermocks "iamhero.dev/internal/runner/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	runnersvc "iamhero.dev/internal/runner/service"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const coreSession = "0b0f7a52-6d6b-4a56-9f0b-7a3c5a1d2e4f"

// coreHosted is the run of an orchestrator that its computer works on.
func coreHosted() *runnermodel.Run {
	now, rn := utc.Now(), bson.NewObjectID()
	return &runnermodel.Run{
		ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "alice", Mode: runnermodel.ModeAuto, State: runnermodel.RunRunning, CreatedAt: now, UpdatedAt: now, LastBeatAt: &now,
		RunnerID: &rn, KeeperSession: true, LeaseEpoch: 1, SessionID: coreSession, Confirmed: true,
		Orchestration: runnermodel.Orchestration{Orchestrator: &runnermodel.OrchestratorJob{ProjectID: bson.NewObjectID(), ProjectKey: "DEMO"}},
	}
}

// coreRuns is the run service of the runner domain over a mock of its storage.
func coreRuns(t *testing.T, store runner.RunStorage) *runnersvc.Runs {
	flows := runnermocks.NewWorkflows(t)
	flows.EXPECT().Signal(mock.Anything, mock.Anything).Return(nil).Maybe()
	s, err := runnersvc.NewRuns(runnersvc.RunConfig{
		Runs: store, Tasks: taskmocks.NewService(t), Available: svcmocks.NewRunAvailability(t), Workflows: flows, Log: zap.NewNop(),
	})
	require.NoError(t, err)
	return s
}

// coreReport is one report of the computer about the run. It returns what was written.
func coreReport(t *testing.T, r *runnermodel.Run, rep runner.Report) map[string]any {
	store := runnermocks.NewRunStorage(t)
	written := map[string]any{}
	store.EXPECT().Get(mock.Anything, "alice", r.ID).Return(r, nil)
	store.EXPECT().ReportByRunner(mock.Anything, r, *r.RunnerID, mock.Anything).RunAndReturn(
		func(_ context.Context, prev *runnermodel.Run, _ bson.ObjectID, set bson.D) (*runnermodel.Run, error) {
			for _, e := range set {
				written[e.Key] = e.Value
			}
			out := *prev
			out.State, _ = written["state"].(string)
			return &out, nil
		})
	rep.KeeperSession, rep.SessionID = true, coreSession
	ctx := proto.WithLeaseEpoch(tenant.Set(context.Background(), "alice"), 1)
	_, err := coreRuns(t, store).Report(ctx, &runnermodel.Runner{ID: *r.RunnerID, TenantID: "alice"}, r.ID.Hex(), &rep)
	require.NoError(t, err)
	return written
}

// coreCheck is the check of the runner domain on a run that it reads as r. It returns
// whether the run is over and what was written to end it.
func coreCheck(t *testing.T, r *runnermodel.Run) (over bool, written map[string]any) {
	store := runnermocks.NewRunStorage(t)
	written = map[string]any{}
	store.EXPECT().Get(mock.Anything, "alice", r.ID).Return(r, nil)
	store.EXPECT().SetIfLive(mock.Anything, "alice", r.ID, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ bson.ObjectID, set bson.D) (bool, error) {
		for _, e := range set {
			written[e.Key] = e.Value
		}
		return true, nil
	}).Maybe()
	store.EXPECT().FailLive(mock.Anything, "alice", r.ID, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ bson.ObjectID, reason string, _ time.Time) (bool, error) {
		written["state"], written["reason"] = runnermodel.RunFailed, reason
		return true, nil
	}).Maybe()
	// A run past its stop and its grace is closed without its computer, as the turn limit does.
	store.EXPECT().CloseOverdue(mock.Anything, r, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ *runnermodel.Run, reason string, _ time.Time) (bool, error) {
		written["state"], written["reason"] = runnermodel.RunFailed, reason
		return true, nil
	}).Maybe()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	a := runnertemporal.NewActivities(store, nil)
	env.RegisterActivity(a.Check)
	val, err := env.ExecuteActivity(a.Check, runnertemporal.Input{TenantID: "alice", RunID: r.ID.Hex()})
	require.NoError(t, err)
	var res runnertemporal.CheckResult
	require.NoError(t, val.Get(&res))
	return res.Over, written
}
