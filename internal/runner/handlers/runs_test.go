package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestRuns_TestRunGoesThroughEveryStateAndStaysInItsTenant(t *testing.T) {
	e, tasks := runEnv(t)
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "bob")
	task := tasks.add("HERO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "acme/portal"})

	require.Contains(t, e.startTest(t, task), "queued")
	require.Contains(t, e.startTest(t, task), "already has a run going", "one live run per task")

	// Bob cannot start a run of Alice's task, and his runner never sees hers.
	code, _ := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/test", nil, "bob"))
	require.Equal(t, http.StatusNotFound, code)
	code, _ = e.lease(t, tokB)
	require.Equal(t, http.StatusNoContent, code)

	code, run := e.lease(t, tokA)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "HERO-1", run.TaskKey)
	require.Equal(t, model.ModeTest, run.Mode)
	require.Equal(t, []string{"acme/portal"}, run.Repos, "the task's repo: tags go to the runner")
	code, _ = e.lease(t, tokA)
	require.Equal(t, http.StatusNoContent, code, "a leased run is not leased twice")

	_, page := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, page, "repo acme/portal", "the line says what the run prepares")

	// Bob's runner cannot heartbeat or report Alice's run.
	code, _ = e.report(t, tokB, run.ID, model.RunRunning)
	require.Equal(t, http.StatusNotFound, code)

	for _, st := range []string{model.RunRunning, model.RunRunning, model.RunExited, model.RunCleaned} {
		c, rep := e.report(t, tokA, run.ID, st)
		require.Equal(t, http.StatusOK, c, st)
		require.Equal(t, st, rep.State)
	}
	code, _ = e.report(t, tokA, run.ID, model.RunRunning)
	require.Equal(t, http.StatusNotFound, code, "a finished run takes no more reports")

	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "id=\"task-runs-auto\"", "after the run is over a new one can start")
	require.Contains(t, body, "cleaned")
	_, body = e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "bob"))
	require.NotContains(t, body, "cleaned", "bob sees none of alice's runs")
}

func TestRuns_StopReachesTheRunnerThroughTheHeartbeatReply(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	task := tasks.add("HERO-2")
	e.startTest(t, task)
	_, run := e.lease(t, tok)
	_, rep := e.report(t, tok, run.ID, model.RunRunning)
	require.False(t, rep.Cancel)

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+run.ID+"/stop", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "stopping")
	_, rep = e.report(t, tok, run.ID, model.RunRunning)
	require.True(t, rep.Cancel)
}

func TestRuns_StopBeforeLeaseCancels(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	task := tasks.add("HERO-3")
	e.startTest(t, task)
	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	runID := between(t, body, "/runs/", "/stop")
	_, body = e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+runID+"/stop", nil, "alice"))
	require.Contains(t, body, "cancelled")
	code, _ := e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code)
}
