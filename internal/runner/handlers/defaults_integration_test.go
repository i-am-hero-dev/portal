//go:build integration

package handlers_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	agentmodel "iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
)

type oneProject struct{ p *projectmodel.Project }

func (o oneProject) List(context.Context) ([]*projectmodel.Project, error) {
	return []*projectmodel.Project{o.p}, nil
}

func TestRunDefaults_ProjectMachineIsPreselectedAndPinsTheRun(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	var tasks *fakeTasks
	var e *env
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		st := storage.NewDefaultStorage(lastSession)
		require.NoError(t, st.EnsureIndexes(context.Background()))
		h.SetRunDefaults(service.NewRunDefaults(st, oneProject{proj}, taskLookup{&tasks}, runnerList{&e}))
	}}
	t.Cleanup(func() { runSetup = nil })
	e2, tk := runEnv(t)
	e = e2
	tasks = tk
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	for _, tok := range []string{tokA, tokB} {
		e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	}
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	runnerB := rs[0].ID.Hex() // newest first: tokB
	task := tasks.add("HERO-1")
	task.ProjectID = proj.ID

	_, page := e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"hands-on"}, "runner": {"6b0000000000000000000000"}}, "alice"))
	require.Contains(t, page, "not one of your paired runners")
	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"hands-on"}, "runner": {runnerB}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")
	require.Contains(t, page, "mode hands-on")

	_, line := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, line, `value="`+runnerB+`" selected`, "the default machine is preselected")
	require.Regexp(t, `id="task-runs-hands-on"[^>]*class="t-btn t-btn-pri"|class="t-btn t-btn-pri"[^>]*id="task-runs-hands-on"`, line, "the default mode is the primary button")

	// The form sends the preselected machine: the run is pinned to it.
	code, _ := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/test", url.Values{"runner": {runnerB}}, "alice"))
	require.Equal(t, http.StatusOK, code)
	code, _ = e.lease(t, tokA)
	require.Equal(t, http.StatusNoContent, code)
	_, run := e.lease(t, tokB)
	require.Equal(t, "HERO-1", run.TaskKey)

	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults/HERO/clear", nil, "alice"))
	require.Contains(t, page, "Run defaults removed.")
	require.NotContains(t, page, "mode hands-on", "the row is gone")
}

// taskLookup and runnerList resolve late: the env is built after the setup.
type taskLookup struct{ f **fakeTasks }

func (l taskLookup) GetByID(ctx context.Context, id string) (*taskmodel.Task, error) {
	return (*l.f).GetByID(ctx, id)
}

type runnerList struct{ e **env }

func (l runnerList) List(ctx context.Context) ([]*model.Runner, error) {
	return (*l.e).store.FindByTenant(ctx)
}

func TestRunDefaults_OrphanRowRemovableAndModeChecked(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	var tasks *fakeTasks
	var e *env
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		st := storage.NewDefaultStorage(lastSession)
		require.NoError(t, st.EnsureIndexes(context.Background()))
		h.SetRunDefaults(service.NewRunDefaults(st, oneProject{proj}, taskLookup{&tasks}, runnerList{&e}))
	}}
	t.Cleanup(func() { runSetup = nil })
	e2, tk := runEnv(t)
	e, tasks = e2, tk
	linux, mac := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloTestOnly, linux))
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, mac))
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	macID, linuxID := rs[0].ID.Hex(), rs[1].ID.Hex() // newest first
	task := tasks.add("HERO-1")
	task.ProjectID = proj.ID

	_, page := e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"auto"}, "runner": {linuxID}}, "alice"))
	require.Contains(t, page, "cannot do auto runs", "a machine without auto cannot be the auto default")
	_, line := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/auto", url.Values{"runner": {linuxID}}, "alice"))
	require.Contains(t, line, "cannot do auto runs", "and a pinned auto run is refused now, not after the lease timeout")

	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"auto"}, "runner": {macID}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")

	proj.Key = "RENAMED" // the saved row now points at a key no project has
	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults/HERO/clear", nil, "alice"))
	require.Contains(t, page, "Run defaults removed.")
	require.NotContains(t, page, "mode auto", "the orphan row is gone")
}

// routeRules lists fixed project rules (the project's repos).
type routeRules struct{ list []agentmodel.Route }

func (r routeRules) ListRoutes(context.Context, string) (*agentevent.RouteList, error) {
	return &agentevent.RouteList{Routes: r.list}, nil
}

func TestRunDefaults_DefaultRepoIsSavedChecked_AndGivenToARunWithoutRepo(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	rules := routeRules{[]agentmodel.Route{{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"}}}
	var tasks *fakeTasks
	var e *env
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		st := storage.NewDefaultStorage(lastSession)
		require.NoError(t, st.EnsureIndexes(context.Background()))
		d := service.NewRunDefaults(st, oneProject{proj}, taskLookup{&tasks}, runnerList{&e})
		d.SetRepoRoutes(rules)
		lastService.SetRepoRoutes(rules)
		lastService.SetRepoDefaults(d)
		h.SetRunDefaults(d)
	}}
	t.Cleanup(func() { runSetup = nil })
	e2, tk := runEnv(t)
	e, tasks = e2, tk
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	task := tasks.add("HERO-1")
	task.ProjectID = proj.ID

	_, page := e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "repo": {"other/repo"}}, "alice"))
	require.Contains(t, page, "is not a repo of this project; its repos: tggo/iamhero.dev")
	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "repo": {"TGGO/iamhero.dev"}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")
	require.Contains(t, page, "repo tggo/iamhero.dev", "saved lowercase; a default with only a repo is a row")

	code, line := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/test", nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, line, "repo tggo/iamhero.dev (project default)")
	_, run := e.lease(t, tok)
	require.Equal(t, []string{"tggo/iamhero.dev"}, run.Repos)

	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults/HERO/clear", nil, "alice"))
	require.Contains(t, page, "Run defaults removed.")
}

// A project default pipeline is saved from the form, shown in the list and
// the select, and an agent run of a task without a pipeline: tag leases with it.
func TestRunDefaults_ProjectPipelineIsUsedByAgentRuns(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	var tasks *fakeTasks
	var e *env
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		st := storage.NewDefaultStorage(lastSession)
		require.NoError(t, st.EnsureIndexes(context.Background()))
		d := service.NewRunDefaults(st, oneProject{proj}, taskLookup{&tasks}, runnerList{&e})
		h.SetRunDefaults(d)
		lastService.SetPipelineDefaults(d)
	}}
	t.Cleanup(func() { runSetup = nil })
	e2, tk := runEnv(t)
	e, tasks = e2, tk
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", `{"version":"v0.1.0","maxRuns":2,"minFreeGB":20,"freeGB":120,"pipelines":["auto@v1","review@v1"],"doctor":[{"name":"herdr","level":"ok","detail":"0.9.5"}]}`, tok))
	task := tasks.add("HERO-1")
	task.ProjectID = proj.ID

	_, page := e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"auto"}, "pipeline": {"not a name"}}, "alice"))
	require.Contains(t, page, "is not a pipeline name")
	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"auto"}, "pipeline": {"review@v1"}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")
	require.Contains(t, page, "pipeline review@v1")
	require.Contains(t, page, `<option value="review@v1" selected>`)

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tok)
	require.Equal(t, "review@v1", run.Pipeline, "the project default, no tag on the task")
}
