//go:build integration

package handlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// Take over on a live agent run stops it; the take-over is queued only
// once the runner reports the run cleaned, pinned to that runner (HERO-224).
func TestTakeOver_LiveAutoRunStopsThenOpensOnClean(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	machine := rs[0].ID
	task := tasks.add("HERO-1")
	now := time.Now()
	auto := &model.Run{
		TenantID: "alice", TaskID: task.ID, TaskKey: task.Key, Mode: model.ModeAuto, Repos: []string{"tggo/iamhero.dev"},
		State: model.RunRunning, SessionID: "1b9e2b7a-4c1d-4e8f-9a2b-3c4d5e6f7a8b", RunnerID: &machine, RunnerName: "mac",
		Confirmed: true, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, lastRuns.Create(context.Background(), auto))

	_, line := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, line, `id="task-runs-takeover"`, "a live agent run can be taken over")
	require.Contains(t, line, "Stop the agent and open its session")

	code, line := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+auto.ID.Hex()+"/takeover", nil, "alice"))
	require.Equal(t, http.StatusOK, code, line)
	require.Contains(t, line, "when the agent stops")
	require.NotContains(t, line, `id="task-runs-takeover"`)

	_, rep := e.report(t, tok, auto.ID.Hex(), model.RunRunning)
	require.True(t, rep.Cancel, "the runner is told to stop the agent")
	code, _ = e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code, "nothing queued while the agent run is live")

	e.report(t, tok, auto.ID.Hex(), model.RunExited)
	code, _ = e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code, "exited is not enough: the session is copied before cleaned")

	e.report(t, tok, auto.ID.Hex(), model.RunCleaned)
	_, take := e.lease(t, tok)
	require.True(t, take.TakeOver)
	require.Equal(t, model.ModeHandsOn, take.Mode)
	require.Equal(t, auto.SessionID, take.ResumeSession)
	require.Equal(t, []string{"tggo/iamhero.dev"}, take.Repos)
}
