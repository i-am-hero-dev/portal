package handlers_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestDelivery_TokenAndPRsOnlyForTheRunnersOwnRunAndRepo(t *testing.T) {
	links := newLinkLog(t)
	e, tasks := runEnvWith(t, aliceApp(t), links.store)
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "bob")
	task := tasks.add("HERO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "acme/portal"})
	e.startTest(t, task)
	_, run := e.lease(t, tokA)

	post := func(tok, path, body string) int {
		code, _ := e.do(t, jsonReq(fmt.Sprintf(path, run.ID), body, tok))
		return code
	}
	require.Equal(t, http.StatusOK, post(tokA, proto.PathPushTokenFmt, `{"repo":"acme/portal"}`))
	require.Equal(t, http.StatusForbidden, post(tokA, proto.PathPushTokenFmt, `{"repo":"evil/repo"}`), "only the run's repos")
	require.Equal(t, http.StatusNotFound, post(tokB, proto.PathPushTokenFmt, `{"repo":"acme/portal"}`), "only the runner's own run")
	_, pull := e.do(t, jsonReq(fmt.Sprintf(proto.PathPullTokenFmt, run.ID), `{"repo":"acme/portal"}`, tokA))
	require.Contains(t, pull, `"token":"ghs_read"`, "the mirror token is the read-only one")
	require.Equal(t, http.StatusForbidden, post(tokA, proto.PathPullTokenFmt, `{"repo":"evil/repo"}`), "read tokens too: only the run's repos")
	require.Equal(t, http.StatusNotFound, post(tokB, proto.PathPullTokenFmt, `{"repo":"acme/portal"}`), "read tokens too: only the runner's own run")

	require.Equal(t, http.StatusUnprocessableEntity, post(tokA, proto.PathOpenPRFmt, `{"repo":"acme/portal","head":"main","base":"main"}`), "head must be hero/<TASK>")
	require.Equal(t, http.StatusOK, post(tokA, proto.PathOpenPRFmt, `{"repo":"acme/portal","head":"hero/HERO-1","base":"main"}`))
	require.Len(t, links.added, 1)
	require.Equal(t, "pr", links.added[0].Kind)

	require.Equal(t, http.StatusUnprocessableEntity, post(tokA, proto.PathDeliveryFmt, `{"repo":"acme/portal","branch":"hero/HERO-1","prURL":"https://evil.example/pull/1"}`), "a PR URL of that repo only")
	require.Equal(t, http.StatusNoContent, post(tokA, proto.PathDeliveryFmt, `{"repo":"acme/portal","branch":"hero/HERO-1","needsPR":"needs PR — gh: not logged in"}`))

	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "needs PR — gh: not logged in", "the flag shows on the task")
}
