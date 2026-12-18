//go:build integration

package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
)

type fakeApp struct{ tenants []string }

func (a fakeApp) RepoToken(_ context.Context, tenantID, _, _ string) (string, time.Time, error) {
	for _, t := range a.tenants {
		if t == tenantID {
			return "ghs_tok", time.Now().Add(time.Hour), nil
		}
	}
	return "", time.Time{}, fmt.Errorf("no access")
}

// ReadToken is RepoToken's read-only twin; its token differs so a test
// sees which one a route minted (HERO-213).
func (a fakeApp) ReadToken(ctx context.Context, tenantID, owner, name string) (string, time.Time, error) {
	if _, _, err := a.RepoToken(ctx, tenantID, owner, name); err != nil {
		return "", time.Time{}, err
	}
	return "ghs_read", time.Now().Add(time.Hour), nil
}

func (a fakeApp) OpenPR(_ context.Context, _, owner, name, _, _, _, _ string) (number int, url string, err error) {
	return 11, "https://github.com/" + owner + "/" + name + "/pull/11", nil
}

type fakeLinks struct {
	mu    sync.Mutex
	added []taskmodel.Link
}

func (f *fakeLinks) AddLink(_ context.Context, _ string, l taskmodel.Link) (*taskmodel.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, l)
	return nil, nil
}

func TestDelivery_TokenAndPRsOnlyForTheRunnersOwnRunAndRepo(t *testing.T) {
	links := &fakeLinks{}
	e, tasks := runEnvWith(t, fakeApp{tenants: []string{"alice"}}, links)
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "bob")
	task := tasks.add("HERO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "tggo/iamhero.dev"})
	e.startTest(t, task)
	_, run := e.lease(t, tokA)

	post := func(tok, path, body string) int {
		code, _ := e.do(t, jsonReq(fmt.Sprintf(path, run.ID), body, tok))
		return code
	}
	require.Equal(t, http.StatusOK, post(tokA, proto.PathPushTokenFmt, `{"repo":"tggo/iamhero.dev"}`))
	require.Equal(t, http.StatusForbidden, post(tokA, proto.PathPushTokenFmt, `{"repo":"evil/repo"}`), "only the run's repos")
	require.Equal(t, http.StatusNotFound, post(tokB, proto.PathPushTokenFmt, `{"repo":"tggo/iamhero.dev"}`), "only the runner's own run")
	_, pull := e.do(t, jsonReq(fmt.Sprintf(proto.PathPullTokenFmt, run.ID), `{"repo":"tggo/iamhero.dev"}`, tokA))
	require.Contains(t, pull, `"token":"ghs_read"`, "the mirror token is the read-only one")
	require.Equal(t, http.StatusForbidden, post(tokA, proto.PathPullTokenFmt, `{"repo":"evil/repo"}`), "read tokens too: only the run's repos")
	require.Equal(t, http.StatusNotFound, post(tokB, proto.PathPullTokenFmt, `{"repo":"tggo/iamhero.dev"}`), "read tokens too: only the runner's own run")

	require.Equal(t, http.StatusUnprocessableEntity, post(tokA, proto.PathOpenPRFmt, `{"repo":"tggo/iamhero.dev","head":"main","base":"main"}`), "head must be hero/<TASK>")
	require.Equal(t, http.StatusOK, post(tokA, proto.PathOpenPRFmt, `{"repo":"tggo/iamhero.dev","head":"hero/HERO-1","base":"main"}`))
	require.Len(t, links.added, 1)
	require.Equal(t, "pr", links.added[0].Kind)

	require.Equal(t, http.StatusUnprocessableEntity, post(tokA, proto.PathDeliveryFmt, `{"repo":"tggo/iamhero.dev","branch":"hero/HERO-1","prURL":"https://evil.example/pull/1"}`), "a PR URL of that repo only")
	require.Equal(t, http.StatusNoContent, post(tokA, proto.PathDeliveryFmt, `{"repo":"tggo/iamhero.dev","branch":"hero/HERO-1","needsPR":"needs PR — gh: not logged in"}`))

	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "needs PR — gh: not logged in", "the flag shows on the task")
}
