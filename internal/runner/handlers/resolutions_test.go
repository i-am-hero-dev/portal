package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/remerge"
	"iamhero.dev/internal/runner/handlers"
	handlermocks "iamhero.dev/internal/runner/handlers/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// A machine that did not turn test jobs on gets the job of a merge patch, may read its
// repo while it has it, and reports what it found.
func TestResolutions_LeaseTokenAndReport(t *testing.T) {
	jobs, held := handlermocks.NewResolutions(t), svcmocks.NewTestJobs(t)
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) { h.SetResolutions(jobs) }}
	t.Cleanup(func() { runSetup = nil })
	e, tasks := runEnvWith(t, aliceApp(t), newLinkLog(t).store)
	task := tasks.add("DEMO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "acme/portal"})
	lastService.SetResolutions(held)
	tok, other := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	job := &remerge.Job{ID: bson.NewObjectID(), Lease: 1, Repo: "acme/portal", SHA: "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"}
	jobs.EXPECT().Lease(mock.Anything, mock.Anything, mock.Anything).Return(nil, remerge.ErrNoJob).Once()
	var holder bson.ObjectID
	jobs.EXPECT().Lease(mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, rn *model.Runner, _ time.Duration) { holder = rn.ID }).Return(job, nil).Once()
	held.EXPECT().Working(mock.Anything, mock.Anything, job.ID, mock.Anything).
		RunAndReturn(func(_ context.Context, rn *model.Runner, _ bson.ObjectID, repo string) (bson.ObjectID, error) {
			if rn.ID != holder || repo != job.Repo {
				return bson.NilObjectID, remerge.ErrNoJob
			}
			return task.ID, nil
		})
	report := &proto.ResolutionReport{Lease: 1, Outcome: proto.ResolutionNone}
	jobs.EXPECT().Report(mock.Anything, mock.Anything, job.ID.Hex(), report).Return(nil).Once()
	jobs.EXPECT().Report(mock.Anything, mock.Anything, job.ID.Hex(), report).Return(remerge.ErrNotYours).Once()

	code, _ := e.do(t, jsonReq(proto.PathResolutionLease, `{}`, tok))
	require.Equal(t, http.StatusNoContent, code)
	code, body := e.do(t, jsonReq(proto.PathResolutionLease, `{}`, tok))
	require.Equal(t, http.StatusOK, code, body)
	var got proto.ResolutionJob
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	require.Equal(t, proto.ResolutionJob{ID: job.ID.Hex(), Lease: 1, Repo: job.Repo, SHA: job.SHA}, got)

	code, body = e.do(t, jsonReq(fmt.Sprintf(proto.PathPushTokenFmt, got.ID), `{"repo":"acme/portal"}`, tok))
	require.Equal(t, http.StatusNotFound, code, "never one that writes: %s", body)
	code, body = e.do(t, jsonReq(fmt.Sprintf(proto.PathPullTokenFmt, got.ID), `{"repo":"acme/portal"}`, tok))
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, `"token":"ghs_read"`)
	for _, c := range []struct{ machine, repo string }{{tok, "evil/repo"}, {other, "acme/portal"}} {
		code, body = e.do(t, jsonReq(fmt.Sprintf(proto.PathPullTokenFmt, got.ID), `{"repo":"`+c.repo+`"}`, c.machine))
		require.Equal(t, http.StatusNotFound, code, body)
	}
	for _, want := range []int{http.StatusNoContent, http.StatusNotFound} {
		code, body = e.do(t, jsonReq(fmt.Sprintf(proto.PathResolutionReportFmt, got.ID), `{"lease":1,"outcome":"none"}`, tok))
		require.Equal(t, want, code, body)
	}
}
