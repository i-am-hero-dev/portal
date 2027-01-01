package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

func TestRuns_ClaimedTaskIsNotLeased(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	task := tasks.add("HERO-4")
	claim := &taskmodel.Claim{ActorName: "Claude Code", ExpiresAt: utc.Now().Add(time.Hour)}

	task.Claim = claim
	require.Contains(t, e.startTest(t, task), "claimed by another session", "refused at start")

	task.Claim = nil
	e.startTest(t, task)
	task.Claim = claim // claimed after it was queued
	code, _ := e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code)
	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "failed")
	require.Contains(t, body, "claimed by another session")
}

func TestRuns_OnlyAgentTasksRun(t *testing.T) {
	e, tasks := runEnv(t)
	task := tasks.add("HERO-5")
	task.Tags = []taskmodel.TagPair{{Key: "computer"}}

	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.NotContains(t, body, "id=\"task-runs-auto\"", "no agent context and no runs: no run button")
	require.Contains(t, body, "runs-why", "the row says why there is no button")
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/test", nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "not for an agent")
	require.NotContains(t, body, "id=\"task-runs-auto\"")

	task.Tags = []taskmodel.TagPair{{Key: "agent/heavy"}}
	_, body = e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "id=\"task-runs-auto\"", "a nested agent context counts")
}

func TestRuns_ReportIsForwardOnlyAndWaitingIsHandsOnOnly(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	task := tasks.add("HERO-7")
	e.startTest(t, task)
	_, run := e.lease(t, tok)

	code, _ := e.report(t, tok, run.ID, model.RunWaiting)
	require.Equal(t, http.StatusUnprocessableEntity, code, "a test run is never waiting for the owner")

	_, rep := e.report(t, tok, run.ID, model.RunExited)
	require.Equal(t, model.RunExited, rep.State)
	code, rep = e.report(t, tok, run.ID, model.RunRunning) // a slow beat arriving late
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, model.RunExited, rep.State, "the run does not move back")
	code, rep = e.report(t, tok, run.ID, model.RunPreparing)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, model.RunExited, rep.State)
}

func TestRuns_StopChecksTheTaskInTheURL(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	one, other := tasks.add("HERO-8"), tasks.add("HERO-9")
	e.startTest(t, one)
	_, run := e.lease(t, tok)

	code, _ := e.do(t, formReq(http.MethodPost, "/tasks/"+other.ID.Hex()+"/runs/"+run.ID+"/stop", nil, "alice"))
	require.Equal(t, http.StatusNotFound, code, "a run is stopped only through its own task")
	_, rep := e.report(t, tok, run.ID, model.RunRunning)
	require.False(t, rep.Cancel, "the wrong-task stop changed nothing")
}

func TestRuns_LeaseAndReportAreNotCacheable(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.startTest(t, tasks.add("HERO-10"))
	resp, err := e.app.Test(jsonReq(proto.PathLease, `{}`, tok), dockertool.RequestLimit)
	require.NoError(t, err)
	var run proto.Run
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&run))
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"), "lease")
	resp, err = e.app.Test(jsonReq(fmt.Sprintf(proto.PathReportFmt, run.ID), `{"state":"running"}`, tok), dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"), "report")
}
func between(t *testing.T, s, a, b string) string {
	t.Helper()
	i := indexOf(s, a)
	require.GreaterOrEqual(t, i, 0)
	rest := s[i+len(a):]
	j := indexOf(rest, b)
	require.GreaterOrEqual(t, j, 0)
	return rest[:j]
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
