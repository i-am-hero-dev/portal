package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const approvalSession = "12345678-1234-4000-8000-123456789abc"

type approvalEnv struct {
	*env
	*sessionMocks
	tasks      *taskBook
	token, run string
	id         bson.ObjectID
	seq        int64
}

// newApprovalEnv leases a hosted run of alice whose project has rules. Its
// command list is open. An option is a project rule, or a func that replaces a
// part of the handler.
func newApprovalEnv(t *testing.T, options ...any) *approvalEnv {
	t.Helper()
	a := &approvalEnv{sessionMocks: newSessionMocks(t)}
	var rules []string
	var extra []func(*handlers.Handler, *approvalEnv)
	for _, o := range options {
		switch v := o.(type) {
		case string:
			rules = append(rules, v)
		case func(*handlers.Handler, *approvalEnv):
			extra = append(extra, v)
		default:
			t.Fatalf("unknown option %T", o)
		}
	}
	a.serve(t, rules, extra)
	a.token = a.pairAs(t, "alice")
	task := a.tasks.add("DEMO-7")
	task.ProjectID = a.project
	a.startTest(t, task)
	code, body := a.runner(t, proto.PathLease, 0, struct{}{})
	require.Equal(t, http.StatusOK, code, body)
	var r proto.Run
	require.NoError(t, json.Unmarshal([]byte(body), &r))
	a.run = r.ID
	var err error
	a.id, err = bson.ObjectIDFromHex(r.ID)
	require.NoError(t, err)
	a.runID = a.id
	a.machineID = *a.stored(t).RunnerID
	code, body = a.runner(t, fmt.Sprintf(proto.PathReportFmt, r.ID), 1, proto.Report{State: model.RunRunning, SessionID: approvalSession, KeeperSession: true})
	require.Equal(t, http.StatusOK, code, body)
	return a
}

func (a *approvalEnv) runner(t *testing.T, path string, epoch int, in any) (status int, answer string) {
	t.Helper()
	raw, err := json.Marshal(in)
	require.NoError(t, err)
	req := jsonReq(path, string(raw), a.token)
	req.Header.Set(proto.LeaseHeader, fmt.Sprint(epoch))
	return a.do(t, req)
}

func (a *approvalEnv) post(t *testing.T, events ...agent.Event) {
	t.Helper()
	for i := range events {
		a.seq++
		events[i].Seq = a.seq
	}
	for len(events) > 0 {
		n := min(len(events), proto.MaxSessionEvents)
		code, body := a.runner(t, fmt.Sprintf(proto.PathSessionEventsFmt, a.run), 1, proto.SessionBatch{LastSeq: events[n-1].Seq, Events: events[:n]})
		require.Equal(t, http.StatusOK, code, body)
		events = events[n:]
	}
}

// ask publishes the request event and reports it as pending.
func (a *approvalEnv) ask(t *testing.T, handle, request, tool, input string) {
	t.Helper()
	a.post(t, agent.Event{Kind: agent.EventApproval, Time: utc.Now(), Approval: &agent.Approval{ID: request, Tool: tool, Input: json.RawMessage(input)}})
	a.pending(t, proto.SessionApproval{Handle: handle, Request: request, Tool: tool})
}

func (a *approvalEnv) pending(t *testing.T, list ...proto.SessionApproval) proto.ApprovalReply {
	t.Helper()
	code, body := a.runner(t, fmt.Sprintf(proto.PathSessionApprovalFmt, a.run), 1, proto.ApprovalExchange{Op: proto.ApprovalSync, Session: approvalSession, Pending: list})
	require.Equal(t, http.StatusOK, code, body)
	var out proto.ApprovalReply
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	return out
}

func (a *approvalEnv) click(t *testing.T, who, handle, decision string, epoch int, change ...func(*http.Request)) (status int, answer string) {
	t.Helper()
	req := pageReq("/runner-sessions/"+a.run+"/approvals", url.Values{"handle": {handle}, "decision": {decision}, "epoch": {fmt.Sprint(epoch)}}, who)
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) Safari/604.1")
	for _, f := range change {
		f(req)
	}
	return a.do(t, req)
}

func (a *approvalEnv) page(t *testing.T) string {
	t.Helper()
	code, body := a.do(t, formReq(http.MethodGet, "/runner-sessions/"+a.run, nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	return body
}

// update is a refresh of the open session panel.
func (a *approvalEnv) update(t *testing.T, query string) string {
	t.Helper()
	req := formReq(http.MethodGet, "/runner-sessions/"+a.run+query, nil, "alice")
	if v := req.URL.Query().Get("after"); v != "" {
		after, err := strconv.ParseInt(v, 10, 64)
		require.NoError(t, err)
		a.after = &after
		defer func() { a.after = nil }()
	}
	req.Header.Set("HX-Target", "runner-session")
	code, body := a.do(t, req)
	require.Equal(t, http.StatusOK, code, body)
	return body
}

// set changes the stored run the way a write of the storage would.
func (a *approvalEnv) set(t *testing.T, change ...bson.E) {
	t.Helper()
	require.NoError(t, lastRuns.Set(t.Context(), "alice", a.id, change))
}

func (a *approvalEnv) stored(t *testing.T) *model.Run {
	t.Helper()
	r, err := lastRuns.Get(t.Context(), "alice", a.id)
	require.NoError(t, err)
	return r
}
