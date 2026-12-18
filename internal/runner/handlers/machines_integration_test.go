//go:build integration

package handlers_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestStartOn_ChosenMachineOnly(t *testing.T) {
	e, tasks := runEnv(t)
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	for _, tok := range []string{tokA, tokB} {
		e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	}
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	require.Len(t, rs, 2)
	tk := tasks.add("HERO-1")

	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+tk.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, `id="task-runs-runner"`, "two machines: a choice")
	require.Contains(t, body, "any machine")
	require.Contains(t, body, `hx-trigger="run-changed-`+tk.ID.Hex()+` from:body`, "pushed, not polled")

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/test", url.Values{"runner": {"6b0000000000000000000000"}}, "alice"))
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "not one of your paired runners")

	// rs is newest first: rs[0] is the second runner (tokB).
	code, body = e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/hands-on", url.Values{"runner": {rs[0].ID.Hex()}}, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	code, _ = e.lease(t, tokA)
	require.Equal(t, http.StatusNoContent, code, "the other machine does not get it")
	_, run := e.lease(t, tokB)
	require.Equal(t, "HERO-1", run.TaskKey)

	e.report(t, tokB, run.ID, model.RunWaiting)
	ws, err := lastService.Waiting(ctxFor("alice"))
	require.NoError(t, err)
	require.Len(t, ws, 1, "a waiting run is listed for the review")

	// The waiting transition is stamped once (HERO-235): it keys the one push
	// per transition, so a repeated waiting heartbeat must not move it.
	require.NotNil(t, ws[0].WaitingAt)
	first := *ws[0].WaitingAt
	e.report(t, tokB, run.ID, model.RunWaiting)
	ws, err = lastService.Waiting(ctxFor("alice"))
	require.NoError(t, err)
	require.Len(t, ws, 1)
	require.True(t, first.Equal(*ws[0].WaitingAt), "a waiting heartbeat keeps the transition time")
}
