package handlers_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// A runner revoked while its lease long-polls gets nothing: no run, no
// token, no endpoint key, and the run stays queued (HERO-156 review).
func TestLease_RevokedDuringThePollGetsNoRun(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	stale := *rs[0] // what the request authenticated before the revoke
	task := tasks.add("HERO-1")
	queueAuto(t, task)
	require.NoError(t, e.store.Revoke(ctxFor("alice"), stale.ID, time.Now()))

	_, err = lastService.Lease(ctxFor("alice"), &stale, 0, false)
	require.ErrorIs(t, err, runner.ErrInvalidToken)
	left, err := lastRuns.ListByTask(ctxFor("alice"), task.ID, 5)
	require.NoError(t, err)
	require.Equal(t, model.RunQueued, left[0].State, "nobody took it")
}

// Revoke ends the queued runs pinned to the runner too: only it could ever
// take them (HERO-156 review).
func TestRevoke_EndsQueuedRunsPinnedToTheRunner(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	task := tasks.add("HERO-1")
	pin := rs[0].ID
	_, err = lastService.StartOn(ctxFor("alice"), task.ID.Hex(), model.ModeTest, &pin, "", model.DangerChoice{})
	require.NoError(t, err)

	code, _ := e.do(t, formReq(http.MethodPost, "/settings/runners/"+pin.Hex()+"/revoke", nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	left, err := lastRuns.ListByTask(ctxFor("alice"), task.ID, 5)
	require.NoError(t, err)
	require.Equal(t, model.RunFailed, left[0].State)
	require.Equal(t, "the runner was revoked", left[0].Reason)
}
