package handlers_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	agentmodel "iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/service"
	tagmocks "iamhero.dev/internal/runner/tags/mocks"
)

func TestRunDefaults_ProjectMachineIsPreselectedAndPinsTheRun(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	e, tasks, _, _ := defaultsEnv(t, "alice", oneProject(t, proj))
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	for _, tok := range []string{tokA, tokB} {
		e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	}
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	runnerB := rs[0].ID.Hex() // newest first: tokB
	task := tasks.add("HERO-1")
	task.ProjectID = proj.ID

	_, page := e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"hands-on"}, "runner": {"6b0000000000000000000000"}}, "alice"))
	require.Contains(t, page, "not one of your paired runners")
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"hands-on"}, "runner": {runnerB}}, "alice"))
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

	_, page = e.do(t, pageReq("/settings/runners/defaults/HERO/clear", nil, "alice"))
	require.Contains(t, page, "Run defaults removed.")
	require.NotContains(t, page, "mode hands-on", "the row is gone")
}

func TestRunDefaults_OrphanRowRemovableAndModeChecked(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	e, tasks, _, _ := defaultsEnv(t, "alice", oneProject(t, proj))
	linux, mac := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloTestOnly, linux))
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, mac))
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	macID, linuxID := rs[0].ID.Hex(), rs[1].ID.Hex() // newest first
	task := tasks.add("HERO-1")
	task.ProjectID = proj.ID

	_, page := e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"auto"}, "runner": {linuxID}}, "alice"))
	require.Contains(t, page, "cannot do auto runs", "a machine without auto cannot be the auto default")
	_, line := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/auto", url.Values{"runner": {linuxID}}, "alice"))
	require.Contains(t, line, "cannot do auto runs", "and a pinned auto run is refused now, not after the lease timeout")

	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"auto"}, "runner": {macID}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")

	// A refused save shows the selects as sent, not as saved.
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"hands-on"}, "runner": {macID}, "approvals": {"maybe Bash"}}, "alice"))
	require.Contains(t, page, "Nothing was saved.")
	require.Contains(t, page, `<option value="hands-on" selected>`)
	require.NotContains(t, page, `<option value="auto" selected>`)
	require.Contains(t, page, `<option value="`+macID+`" selected>`)
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "approvals": {"maybe Bash"}}, "alice"))
	require.NotContains(t, page, `<option value="auto" selected>`, "also a choice taken back")
	require.NotContains(t, page, `<option value="`+macID+`" selected>`)

	proj.Key = "RENAMED" // the saved row now points at a key no project has
	_, page = e.do(t, pageReq("/settings/runners/defaults/HERO/clear", nil, "alice"))
	require.Contains(t, page, "Run defaults removed.")
	require.NotContains(t, page, "mode auto", "the orphan row is gone")
}

// routeRules lists fixed project rules (the project's repos).
func routeRules(t *testing.T, tenantID string, projectID bson.ObjectID, list ...agentmodel.Route) *tagmocks.RouteLister {
	m := tagmocks.NewRouteLister(t)
	m.EXPECT().ListRoutes(inTenant(tenantID), projectID.Hex()).Return(&agentevent.RouteList{Routes: list}, nil).Maybe()
	return m
}

func TestRunDefaults_DefaultRepoIsSavedChecked_AndGivenToARunWithoutRepo(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	rules := routeRules(t, "alice", proj.ID, agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/acme/portal"})
	e, tasks, _, _ := defaultsEnv(t, "alice", oneProject(t, proj), func(_ *handlers.Handler, d *service.RunDefaults) {
		d.SetRepoRoutes(rules)
		lastService.SetRepoRoutes(rules)
		lastService.SetRepoDefaults(d)
	})
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	task := tasks.add("HERO-1")
	task.ProjectID = proj.ID

	_, page := e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "repo": {"other/repo"}}, "alice"))
	require.Contains(t, page, "is not a repo of this project; its repos: acme/portal")
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "repo": {"ACME/portal"}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")
	require.Contains(t, page, "repo acme/portal", "saved lowercase; a default with only a repo is a row")

	code, line := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/test", nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, line, "repo acme/portal (project default)")
	_, run := e.lease(t, tok)
	require.Equal(t, []string{"acme/portal"}, run.Repos)

	_, page = e.do(t, pageReq("/settings/runners/defaults/HERO/clear", nil, "alice"))
	require.Contains(t, page, "Run defaults removed.")
}

// A project default pipeline is saved from the form, shown in the list and
// the select, and an agent run of a task without a pipeline: tag leases with it.
func TestRunDefaults_ProjectPipelineIsUsedByAgentRuns(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	e, tasks, _, _ := defaultsEnv(t, "alice", oneProject(t, proj), func(_ *handlers.Handler, d *service.RunDefaults) {
		lastService.SetPipelineDefaults(d)
	})
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", `{"version":"v0.1.0","maxRuns":2,"minFreeGB":20,"freeGB":120,"pipelines":["auto@v1","review@v1"],"doctor":[{"name":"herdr","level":"ok","detail":"0.9.5"}]}`, tok))
	task := tasks.add("HERO-1")
	task.ProjectID = proj.ID

	_, page := e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"auto"}, "pipeline": {"not a name"}}, "alice"))
	require.Contains(t, page, "is not a pipeline name")
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "mode": {"auto"}, "pipeline": {"review@v1"}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")
	require.Contains(t, page, "pipeline review@v1")
	require.Contains(t, page, `<option value="review@v1" selected>`)

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tok)
	require.Equal(t, "review@v1", run.Pipeline, "the project default, no tag on the task")
}

func TestRunnersPage_ALinkPicksTheProjectOfTheDefaults(t *testing.T) {
	e, _, _, _ := defaultsEnv(t, "alice", twoProjects(t))
	for path, want := range map[string]string{"": "ACME", "?project=DEMO": "DEMO", "?project=%3Cimg%3E": "ACME"} {
		code, page := e.do(t, formReq(http.MethodGet, "/settings/runners"+path, nil, "alice"))
		require.Equal(t, http.StatusOK, code)
		require.Contains(t, page, `value="`+want+`" selected`, path)
		require.NotContains(t, page, "<img>")
	}
}
