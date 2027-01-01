package handlers_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/errx"
)

func ownForm(path string, v url.Values) *http.Request {
	r := formReq(http.MethodPost, path, v, "alice")
	r.Header.Set("HX-Request", "true")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return r
}

// The whole way of danger mode through the hub: the owner's switch with its
// audit entry, refused callers, which machine gets the run, what the page shows.
func TestDanger_FromTheSwitchToTheSession(t *testing.T) {
	d := newDangerEnv(t)
	e, tasks, proj := d.env, d.tasks, d.proj
	old, fresh := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, old))
	task := tasks.add("DEMO-1")
	task.ProjectID = proj.ID
	runs := "/tasks/" + task.ID.Hex() + "/runs"
	const settings = "/settings/runners/defaults"
	on := url.Values{"project": {"DEMO"}, "danger": {"on"}, "approvals": {"deny Bash(rm *)"}, "pipeline": {model.SessionPipeline}}

	// Neither another site nor an API token turns it on.
	code, _ := e.do(t, formReq(http.MethodPost, settings, on, "alice"))
	require.Equal(t, http.StatusForbidden, code)
	req := ownForm(settings, on)
	req.Header.Set("X-Test-Token", "1")
	_, body := e.do(t, req)
	require.NotContains(t, body, "Run defaults saved.")
	require.Contains(t, body, "only a signed-in member")

	_, body = e.do(t, ownForm(settings, on))
	require.Contains(t, body, "Run defaults saved.")
	audits := d.dangerAudits(t, 1)
	require.Equal(t, "alice", audits[0].UserID)
	require.Contains(t, fmt.Sprint(audits[0].To), "ip")

	// Refused with the reason: outside the sandbox, and with old machines only.
	_, body = e.do(t, ownForm(runs+"/hands-on", nil))
	require.Contains(t, body, "only in a sandbox")
	_, body = e.do(t, ownForm(runs+"/auto", nil))
	require.Contains(t, body, "none of your machines knows danger mode yet")
	left, err := lastRuns.ListByTask(ctxFor("alice"), task.ID, 5)
	require.NoError(t, err)
	require.Empty(t, left, "nothing was started")

	e.do(t, jsonReq("/api/runner/v1/hello", strings.Replace(helloOK, "{", `{"danger":true,"pipelines":["auto@v1","claude-session@v1"],`, 1), fresh))
	_, body = e.do(t, ownForm(runs+"/auto", nil))
	require.Contains(t, body, `data-testid="run-danger"`, "the run card shows the badge")
	code, _ = e.lease(t, old)
	require.Equal(t, http.StatusNoContent, code, "an old runner would start it with approvals")
	runner := func(path string, epoch int, in any) (int, string) {
		raw, err := json.Marshal(in)
		require.NoError(t, err)
		req := jsonReq(path, string(raw), fresh)
		req.Header.Set(proto.LeaseHeader, strconv.Itoa(epoch))
		return e.do(t, req)
	}
	code, body = runner(proto.PathLease, 0, struct{}{})
	require.Equal(t, http.StatusOK, code, body)
	var run proto.Run
	require.NoError(t, json.Unmarshal([]byte(body), &run))
	require.True(t, run.Danger)
	const session = "12345678-1234-4000-8000-123456789abc"
	code, body = runner(fmt.Sprintf(proto.PathReportFmt, run.ID), 1, proto.Report{State: model.RunRunning, SessionID: session, KeeperSession: true})
	require.Equal(t, http.StatusOK, code, body)
	// What the agent asks all the same is answered at once and never shown.
	code, body = runner(fmt.Sprintf(proto.PathSessionApprovalFmt, run.ID), 1, proto.ApprovalExchange{
		Op: proto.ApprovalSync, Session: session,
		Pending: []proto.SessionApproval{{Handle: strings.Repeat("a", 64), Request: "req-1", Tool: "Bash"}},
	})
	require.Equal(t, http.StatusOK, code, body)
	var reply proto.ApprovalReply
	require.NoError(t, json.Unmarshal([]byte(body), &reply))
	require.Equal(t, model.Allow, reply.Pending[0].Decision)
	code, page := e.do(t, formReq(http.MethodGet, "/runner-sessions/"+run.ID, nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, page, `data-testid="run-danger"`)
	require.Contains(t, page, "danger mode: every tool call allowed")
	require.Contains(t, page, "project default")
	require.NotContains(t, page, `id="allow-`)
	require.Contains(t, page, "Decisions · 1", "one line for the run, not one per call")
}

// The project has danger mode on and a person starts one session without it:
// that is a change too, with who and from where. A standard run is not in
// danger mode at all; its card says that the sandbox allows everything.
func TestDanger_OffForOneStartIsAudited(t *testing.T) {
	d := newDangerEnv(t)
	e, tasks, proj := d.env, d.tasks, d.proj
	token := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", strings.Replace(helloOK, "{", `{"danger":true,"pipelines":["auto@v1","claude-session@v1"],`, 1), token))
	const settings = "/settings/runners/defaults"
	form := url.Values{"project": {"DEMO"}, "danger": {"on"}, "pipeline": {model.SessionPipeline}}
	_, body := e.do(t, ownForm(settings, form))
	require.Contains(t, body, "Run defaults saved.")
	task := tasks.add("DEMO-1")
	task.ProjectID = proj.ID
	_, body = e.do(t, ownForm("/tasks/"+task.ID.Hex()+"/runs/auto", url.Values{"danger": {"off"}}))
	require.NotContains(t, body, `data-testid="run-danger"`)
	require.NotContains(t, body, `data-testid="run-sandbox-allowed"`)
	got := d.dangerAudits(t, 2)[1]
	require.Equal(t, "alice", got.UserID)
	require.Contains(t, fmt.Sprint(got.From), "true")
	for _, want := range []string{"false", "DEMO-1", "ip", "device"} {
		require.Contains(t, fmt.Sprint(got.To), want)
	}

	form.Del("pipeline")
	_, body = e.do(t, ownForm(settings, form))
	require.Contains(t, body, "Run defaults saved.")
	other := tasks.add("DEMO-2")
	other.ProjectID = proj.ID
	_, body = e.do(t, ownForm("/tasks/"+other.ID.Hex()+"/runs/auto", nil))
	require.Contains(t, body, `data-testid="run-sandbox-allowed"`)
	require.NotContains(t, body, `data-testid="run-danger"`)
	d.dangerAudits(t, 2) // nothing was switched
}

// dangerEnv is a hub with run defaults, their audit log and the session page.
type dangerEnv struct {
	env     *env
	tasks   *taskBook
	proj    *projectmodel.Project
	entries []auditmodel.Audit
}

func newDangerEnv(t *testing.T) *dangerEnv {
	t.Helper()
	d := &dangerEnv{proj: &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}}
	audit := svcmocks.NewAuditor(t)
	audit.EXPECT().Insert(inTenant("alice"), anything).Run(func(_ context.Context, a *auditmodel.Audit) {
		// The values as the log keeps them: documents with their field names.
		kept := *a
		kept.From, kept.To = asDocument(t, a.From), asDocument(t, a.To)
		d.entries = append(d.entries, kept)
	}).Maybe()
	// Danger mode answers every request by itself, so nothing is stored or read back.
	approvals := svcmocks.NewApprovalStore(t)
	pages := svcmocks.NewSessionViewStore(t)
	theRun := mock.MatchedBy(func(r *model.Run) bool { return r.TenantID == "alice" && r.TaskKey == "DEMO-1" })
	pages.EXPECT().SessionPage(inTenant("alice"), theRun, anything, anything).Return(model.SessionPage{}, nil).Maybe()
	pages.EXPECT().SentCommands(inTenant("alice"), theRun).Return(nil, false, nil).Maybe()
	runners := svcmocks.NewSessionRunners(t)
	runners.EXPECT().FindActive(inTenant("alice")).RunAndReturn(func(ctx context.Context) ([]*model.Runner, error) {
		return d.env.store.FindActive(ctx)
	}).Maybe()
	runners.EXPECT().FindByID(inTenant("alice"), anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*model.Runner, error) {
		all, err := d.env.store.FindActive(ctx)
		if i := slices.IndexFunc(all, func(r *model.Runner) bool { return r.ID == id }); i >= 0 {
			return all[i], nil
		}
		return nil, cmp.Or(err, error(errx.NotFound("runner not found")))
	}).Maybe()
	d.env, d.tasks, _, _ = defaultsEnv(t, "alice", oneProject(t, d.proj), func(h *handlers.Handler, defaults *service.RunDefaults) {
		defaults.SetAudit(audit)
		lastService.SetDefaults(defaults)
		lookup := lateTasks(t, &lastTasks)
		relay := &service.SessionApprovals{Runs: lastRuns, Store: approvals, Tasks: lookup, Rules: defaults}
		h.SetSessionApprovals(relay)
		h.SetSessionReader(service.SessionReader{Runners: runners, Runs: lastRuns, Tasks: lookup, Store: pages, Approvals: relay})
	})
	return d
}

func asDocument(t *testing.T, v any) any {
	if v == nil {
		return nil
	}
	raw, err := bson.Marshal(v)
	assert.NoError(t, err)
	var doc bson.D
	assert.NoError(t, bson.Unmarshal(raw, &doc))
	return doc
}

// dangerAudits are the entries about danger mode, which there are n of.
func (d *dangerEnv) dangerAudits(t *testing.T, n int) []auditmodel.Audit {
	t.Helper()
	require.Len(t, d.entries, n)
	for _, e := range d.entries {
		require.Equal(t, "runner_danger", e.ObjectResource)
	}
	return d.entries
}
