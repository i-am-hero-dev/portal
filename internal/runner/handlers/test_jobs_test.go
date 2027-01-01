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

	"iamhero.dev/internal/runner/handlers"
	handlermocks "iamhero.dev/internal/runner/handlers/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

// A machine with an agent run gets a test job too, may read its repo while the job
// runs, and gets nothing more once it ended. Which machine may have which job is
// decided by the jobs; here the endpoints ask about the right one.
func TestTestJobs_LeaseTokenAndReport(t *testing.T) {
	jobs, held := handlermocks.NewTestJobs(t), svcmocks.NewTestJobs(t)
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) { h.SetTestJobs(jobs) }}
	t.Cleanup(func() { runSetup = nil })
	e, tasks := runEnvWith(t, aliceApp(t), newLinkLog(t).store)
	lastService.SetTestJobs(held)
	tok, off := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	for machine, body := range map[string]string{tok: `{"version":"2","testJobs":true}`, off: `{"version":"2"}`} {
		code, answer := e.do(t, jsonReq(proto.PathHello, body, machine))
		require.Equal(t, http.StatusOK, code, answer)
	}
	paired, err := e.store.FindByTenant(ctxFor("alice")) // newest first
	require.NoError(t, err)
	offID, onID := paired[0].ID, paired[1].ID
	on := mock.MatchedBy(func(r *model.Runner) bool { return r.ID == onID && r.TenantID == "alice" && r.Status.TestJobs })
	without := mock.MatchedBy(func(r *model.Runner) bool { return r.ID == offID && !r.Status.TestJobs })
	task := tasks.add("DEMO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "acme/portal"})
	e.startTest(t, task)
	code, _ := e.lease(t, tok)
	require.Equal(t, http.StatusOK, code)

	job := &testtrain.Job{ID: bson.NewObjectID(), Lease: 1, Command: "make e2e", Limit: time.Hour}
	ended := false
	jobs.EXPECT().Lease(mock.Anything, without, 50*time.Millisecond).Return(nil, testtrain.ErrNoJob).Once()
	jobs.EXPECT().Lease(mock.Anything, on, 50*time.Millisecond).Return(job, nil).Once()
	held.EXPECT().Working(mock.Anything, on, job.ID, "acme/portal").RunAndReturn(func(context.Context, *model.Runner, bson.ObjectID, string) (bson.ObjectID, error) {
		if ended {
			return bson.NilObjectID, testtrain.ErrNoJob
		}
		return task.ID, nil
	})
	held.EXPECT().Working(mock.Anything, on, job.ID, "evil/repo").Return(bson.NilObjectID, testtrain.ErrNoJob).Once()
	held.EXPECT().Working(mock.Anything, without, job.ID, "acme/portal").Return(bson.NilObjectID, testtrain.ErrNoJob).Once()
	two := 2
	running := &testtrain.Report{Lease: 1, State: testtrain.Running}
	jobs.EXPECT().Report(mock.Anything, without, job.ID.Hex(), running).Return(testtrain.ErrNotYours).Once()
	jobs.EXPECT().Report(mock.Anything, on, job.ID.Hex(), &testtrain.Report{Lease: 1, State: testtrain.Failed, ExitCode: &two, Log: "two failed"}).
		Run(func(context.Context, *model.Runner, string, *testtrain.Report) { ended = true }).Return(nil).Once()
	jobs.EXPECT().Report(mock.Anything, on, job.ID.Hex(), running).Return(testtrain.ErrNotYours).Once()

	code, _ = e.do(t, jsonReq(proto.PathTestLease, `{}`, off))
	require.Equal(t, http.StatusNoContent, code, "its owner did not turn test jobs on")
	code, body := e.do(t, jsonReq(proto.PathTestLease, `{}`, tok))
	require.Equal(t, http.StatusOK, code, body)
	var j proto.TestJob
	require.NoError(t, json.Unmarshal([]byte(body), &j))
	require.Equal(t, 3600, j.LimitSeconds)
	require.Equal(t, "make e2e", j.Command)

	post := func(machine, path, in string) (int, string) {
		return e.do(t, jsonReq(fmt.Sprintf(path, j.ID), in, machine))
	}
	code, body = post(tok, proto.PathPullTokenFmt, `{"repo":"acme/portal"}`)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, `"token":"ghs_read"`)
	for _, c := range []struct{ machine, path, in string }{
		{tok, proto.PathPushTokenFmt, `{"repo":"acme/portal"}`},
		{tok, proto.PathPullTokenFmt, `{"repo":"evil/repo"}`},
		{off, proto.PathPullTokenFmt, `{"repo":"acme/portal"}`},
		{off, proto.PathTestReportFmt, `{"lease":1,"state":"running"}`},
	} {
		code, body = post(c.machine, c.path, c.in)
		require.Equal(t, http.StatusNotFound, code, body)
	}
	code, body = post(tok, proto.PathTestReportFmt, `{"lease":1,"state":"failed","exitCode":2,"log":"two failed"}`)
	require.Equal(t, http.StatusNoContent, code, body)
	code, _ = post(tok, proto.PathPullTokenFmt, `{"repo":"acme/portal"}`)
	require.Equal(t, http.StatusNotFound, code, "the job ended")
	code, _ = post(tok, proto.PathTestReportFmt, `{"lease":1,"state":"running"}`)
	require.Equal(t, http.StatusNotFound, code)
}
