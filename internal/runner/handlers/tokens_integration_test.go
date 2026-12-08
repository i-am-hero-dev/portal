//go:build integration

package handlers_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

type fakeTokens struct {
	mu      sync.Mutex
	minted  []string
	revoked []string
}

func (f *fakeTokens) MintRun(_ context.Context, in *apitoken.RunTokenInput) (string, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.minted = append(f.minted, in.RunID+" "+in.TaskKey)
	return "ihr_run_" + in.RunID, time.Now().Add(apitoken.RunTokenTTL), nil
}

func (f *fakeTokens) RevokeRun(_ context.Context, _, runID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, runID)
	return nil
}

// queueAuto inserts an auto run of task for alice (no auto button yet).
func queueAuto(t *testing.T, task *taskmodel.Task) {
	t.Helper()
	now := time.Now()
	require.NoError(t, lastRuns.Create(context.Background(), &model.Run{
		TenantID: "alice", TaskID: task.ID, TaskKey: task.Key, Mode: model.ModeAuto,
		State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}))
}

func TestRunTokens_AutoRunGetsOneTestRunDoesNot_RevokedWhenTheAgentIsDone(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	task := tasks.add("HERO-1")

	e.startTest(t, task)
	_, run := e.lease(t, tok)
	require.Empty(t, run.MCPToken, "a test run runs no agent: no token")
	for _, st := range []string{model.RunExited, model.RunCleaned} {
		e.report(t, tok, run.ID, st)
	}

	queueAuto(t, task)
	_, run = e.lease(t, tok)
	require.Equal(t, "ihr_run_"+run.ID, run.MCPToken)
	require.Equal(t, []string{run.ID + " HERO-1"}, lastTokens.minted)

	e.report(t, tok, run.ID, model.RunRunning)
	e.report(t, tok, run.ID, model.RunExited)
	require.Equal(t, []string{run.ID}, lastTokens.revoked, "the agent is done: the token goes")
	id, err := bson.ObjectIDFromHex(run.ID)
	require.NoError(t, err)
	got, err := lastRuns.Get(context.Background(), "alice", id)
	require.NoError(t, err)
	require.Equal(t, model.TokenRevoked, got.TokenState, "the run shows the state, never the value")
}

func TestRunTokens_RevokingTheRunnerEndsItsRunsAndTokens(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	task := tasks.add("HERO-1")
	queueAuto(t, task)
	_, run := e.lease(t, tok)
	require.NotEmpty(t, run.MCPToken)

	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	code, _ := e.do(t, formReq(http.MethodPost, "/settings/runners/"+rs[0].ID.Hex()+"/revoke", nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, []string{run.ID}, lastTokens.revoked)
	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "the runner was revoked")
}
