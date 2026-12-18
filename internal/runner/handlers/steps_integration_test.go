//go:build integration

package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// An auto run on its second try: the runner's steps reach the task page,
// the running pass is marked, and a malformed list is refused.
func TestSteps_ReportedStepsShowOnTheTaskPage(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloAutoV1, tok))
	task := tasks.add("HERO-1")
	queueAuto(t, task)
	code, run := e.lease(t, tok)
	require.Equal(t, http.StatusOK, code)

	steps := `[{"name":"agent","try":1,"status":"ok","startedAt":"2026-12-12T10:00:00Z","endedAt":"2026-12-12T10:05:00Z","result":"exit 0"},` +
		`{"name":"verify","try":1,"status":"failed","startedAt":"2026-12-12T10:05:00Z","endedAt":"2026-12-12T10:06:00Z","result":"5 error(s)"},` +
		`{"name":"agent","try":2,"status":"running","startedAt":"2026-12-12T10:06:00Z"}]`
	st, _ := e.do(t, jsonReq("/api/runner/v1/runs/"+run.ID+"/report", `{"state":"running","step":"agent · try 2 of 6","steps":`+steps+`}`, tok))
	require.Equal(t, http.StatusOK, st)

	_, line := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, line, `data-testid="run-steps"`)
	require.Contains(t, line, "verify 1")
	require.Contains(t, line, "5 error(s)")
	require.Contains(t, line, `aria-current="step"`)

	bad, _ := e.do(t, jsonReq("/api/runner/v1/runs/"+run.ID+"/report", `{"state":"running","steps":[{"name":"<b>","try":1,"status":"ok"}]}`, tok))
	require.NotEqual(t, http.StatusOK, bad)
}
