//go:build integration

package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// fakeTasks serves tasks by id per tenant.
type fakeTasks struct {
	mu sync.Mutex
	by map[string]*taskmodel.Task // tenant/id -> task
}

// add creates a task of alice, the tenant of every test here.
func (f *fakeTasks) add(key string) *taskmodel.Task {
	const tenantID = "alice"
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &taskmodel.Task{ID: bson.NewObjectID(), Key: key, TenantID: tenantID, Tags: []taskmodel.TagPair{{Key: "agent"}}}
	f.by[tenantID+"/"+t.ID.Hex()] = t
	return t
}

func (f *fakeTasks) GetByID(ctx context.Context, id string) (*taskmodel.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.by[tenant.MustGet(ctx)+"/"+id]; ok {
		cp := *t
		return &cp, nil
	}
	return nil, errx.NotFound("task not found")
}

type yes struct{}

func (yes) Available(context.Context, *taskmodel.Task) (bool, error) { return true, nil }

type noWorkflows struct{}

func (noWorkflows) StartRun(context.Context, *model.Run) error { return nil }
func (noWorkflows) Signal(context.Context, *model.Run) error   { return nil }

func runEnv(t *testing.T) (*env, *fakeTasks) {
	t.Helper()
	return runEnvWith(t, nil, nil)
}

// runEnvWith also enables branch delivery with app and links (HERO-170).
func runEnvWith(t *testing.T, app service.AppGitHub, links service.TaskLinks) (*env, *fakeTasks) {
	t.Helper()
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_runs")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	runs := storage.NewRunStorage(ses)
	require.NoError(t, runs.EnsureIndexes(context.Background()))
	tasks := &fakeTasks{by: map[string]*taskmodel.Task{}}
	rs, err := service.NewRuns(service.RunConfig{Runs: runs, Tasks: tasks, Available: yes{}, Workflows: noWorkflows{}, Log: zap.NewNop()})
	require.NoError(t, err)
	rs.SetPollEvery(10 * time.Millisecond)
	if app != nil {
		rs.SetDelivery(app, links)
	}
	lastRuns, lastTokens, lastStatus, lastService = runs, &fakeTokens{}, &fakeStatus{}, rs
	rs.SetTokens(lastTokens)
	rs.SetAgentRuns(fakeEndpoint{}, lastStatus)
	lastSession = ses
	setups := append([]func(*handlers.Handler){func(h *handlers.Handler) { h.SetRuns(rs); h.SetLeaseWait(50 * time.Millisecond) }}, runSetup...)
	e := newEnv(t, setups...)
	rs.SetRunnerCheck(e.store)
	return e, tasks
}

// lastRuns / lastTokens: the storage and token fake of the newest runEnv
// (tests insert auto runs directly; there is no auto button yet).
var (
	lastRuns   *storage.RunStorage
	lastTokens *fakeTokens
	lastStatus *fakeStatus
	// lastService is the run service, for tests that add options.
	lastService *service.Runs
	// lastSession is the MongoDB session; runSetup runs on the handler
	// before its routes are registered (tests that enable more parts).
	lastSession *mg.Session
	runSetup    []func(*handlers.Handler)
)

// startTest queues a test-mode run as alice (no button on the page any more).
func (e *env) startTest(t *testing.T, task *taskmodel.Task) string {
	t.Helper()
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/test", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	return body
}

func (e *env) lease(t *testing.T, token string) (int, proto.Run) {
	t.Helper()
	code, body := e.do(t, jsonReq(proto.PathLease, `{}`, token))
	var r proto.Run
	if code == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &r))
	}
	return code, r
}

func (e *env) report(t *testing.T, token, runID, state string) (int, proto.ReportReply) {
	t.Helper()
	code, body := e.do(t, jsonReq(fmt.Sprintf(proto.PathReportFmt, runID), `{"state":"`+state+`","sessionID":"1b9e2b7a-4c1d-4e8f-9a2b-3c4d5e6f7a8b","folder":"/srv/hero-runner/runs/x"}`, token))
	var out proto.ReportReply
	if code == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &out))
	}
	return code, out
}

func TestRuns_TestRunGoesThroughEveryStateAndStaysInItsTenant(t *testing.T) {
	e, tasks := runEnv(t)
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "bob")
	task := tasks.add("HERO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "tggo/iamhero.dev"})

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
	require.Equal(t, []string{"tggo/iamhero.dev"}, run.Repos, "the task's repo: tags go to the runner")
	code, _ = e.lease(t, tokA)
	require.Equal(t, http.StatusNoContent, code, "a leased run is not leased twice")

	_, page := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, page, "repo tggo/iamhero.dev", "the line says what the run prepares")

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
	resp, err := e.app.Test(jsonReq(proto.PathLease, `{}`, tok))
	require.NoError(t, err)
	var run proto.Run
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&run))
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"), "lease")
	resp, err = e.app.Test(jsonReq(fmt.Sprintf(proto.PathReportFmt, run.ID), `{"state":"running"}`, tok))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"), "report")
}
