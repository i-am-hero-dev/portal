//go:build integration

package handlers_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestHandsOn_ResumeIsPinnedToTheSameRunner(t *testing.T) {
	e, tasks := runEnv(t)
	tokA, tokA2 := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	tk := tasks.add("HERO-1")

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/hands-on", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tokA)
	require.Equal(t, model.ModeHandsOn, run.Mode)
	require.Empty(t, run.MCPToken, "hands-on uses the owner's own Claude: no run token")

	_, body = e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/"+run.ID+"/resume", nil, "alice"))
	require.Contains(t, body, "only a hands-on run with a session", "no session yet")
	e.do(t, jsonReq("/api/runner/v1/runs/"+run.ID+"/report", `{"state":"running","sessionID":"3180ec6a-4009-4704-9926-3cfe6874fd22"}`, tokA))
	_, body = e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/"+run.ID+"/resume", nil, "alice"))
	require.Contains(t, body, "open it in herdr instead", "a live run is opened in herdr, not resumed")
	e.report(t, tokA, run.ID, model.RunExited)
	e.report(t, tokA, run.ID, model.RunCleaned)

	_, body = e.do(t, formReq(http.MethodGet, "/tasks/"+tk.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "Resume")
	// Someone else claimed it later (well after the run): no resume over them.
	tk.Claim = &taskmodel.Claim{ActorName: "another agent", ClaimedAt: time.Now().Add(10 * time.Minute), ExpiresAt: time.Now().Add(time.Hour)}
	_, body = e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/"+run.ID+"/resume", nil, "alice"))
	require.Contains(t, body, "another agent", "a claim from outside the run's life refuses the resume")
	// The agent of that session claimed the task during the run; resuming it is allowed.
	tk.Claim = &taskmodel.Claim{ActorName: "MCP · Claude Code", ClaimedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	code, body = e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/"+run.ID+"/resume", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)

	code, _ = e.lease(t, tokA2)
	require.Equal(t, http.StatusNoContent, code, "another machine of the same owner cannot take it")
	_, again := e.lease(t, tokA)
	require.Equal(t, "1b9e2b7a-4c1d-4e8f-9a2b-3c4d5e6f7a8b", again.ResumeSession, "the session the run last reported")
}
