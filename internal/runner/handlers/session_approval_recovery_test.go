package handlers_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/secretmark"
)

// The hub recorded a rule's decision, but its reply was lost. The runner then
// reports the request as pending: nobody can make another one.
func TestWebApproval_LostRuleReplyKeepsTheDecision(t *testing.T) {
	const rule = "deny Bash(rm *)"
	a := newApprovalEnv(t, rule)
	got := a.keepsDecisions()
	h := strings.Repeat("5", 64)
	settle := proto.ApprovalExchange{Op: proto.ApprovalSettle, Session: approvalSession, Handle: h, Tool: "Bash", Decision: proto.Deny, Rule: rule}
	code, body := a.runner(t, fmt.Sprintf(proto.PathSessionApprovalFmt, a.run), 1, settle)
	require.Equal(t, http.StatusOK, code, body)
	a.ask(t, h, "req-9", "Bash", `{"command":"rm x"}`)
	// The store reports a logged request with its decision.
	decided := model.SessionApproval{Handle: h, Request: "req-9", Tool: "Bash", Decision: proto.Deny}
	a.set(t, bson.E{Key: "sessionApprovals.pending", Value: []model.SessionApproval{decided}})
	require.NotContains(t, a.page(t), `id="allow-`)
	_, body = a.click(t, "alice", h, proto.Allow, 1)
	require.Contains(t, body, "already answered: deny")
	// Also when the pending list has lost the decision, the log keeps it.
	decided.Decision = ""
	a.set(t, bson.E{Key: "sessionApprovals.pending", Value: []model.SessionApproval{decided}})
	_, body = a.click(t, "alice", h, proto.Allow, 1)
	require.Contains(t, body, "already answered: deny")
	require.Len(t, *got, 3, "the rule, then the two clicks that the store did not take")
	require.Equal(t, []string{proto.Deny, model.ApprovedByRule}, []string{(*got)[0].Decision, (*got)[0].Via})
}

// A runner that lost its own mask sends a credential of the lease in the open.
func TestWebApproval_HubMasksWhatTheLeaseHandedOut(t *testing.T) {
	const planted = "planted-model-key-4711" // invented; no pattern knows it
	a := newApprovalEnv(t)
	marks, err := secretmark.New(planted)
	require.NoError(t, err)
	a.set(t, bson.E{Key: "secretMarks", Value: marks})
	a.ask(t, strings.Repeat("7", 64), "req-11", "Bash", `{"command":"echo \u0070lanted-model-key-4711 `+planted+` done"}`)
	page := a.page(t)
	require.Contains(t, page, "echo [REDACTED] [REDACTED] done")
	require.NotContains(t, page, planted)
	require.NotEmpty(t, a.rows)
	require.NotContains(t, fmt.Sprint(a.rows), planted, "what goes to the event store")
	require.NotContains(t, fmt.Sprintf("%+v", *a.stored(t)), planted, "what stays on the run")
}

// The lease itself stores what recognises the credentials it hands out.
func TestLease_MarksTheCredentialsItHandsOut(t *testing.T) {
	e, tasks := runEnv(t)
	token := e.pairAs(t, "alice")
	task := tasks.add("DEMO-8")
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	code, leased := e.lease(t, token)
	require.Equal(t, http.StatusOK, code)
	require.NotEmpty(t, leased.MCPToken)
	require.NotEmpty(t, leased.EndpointKey)
	id, err := bson.ObjectIDFromHex(leased.ID)
	require.NoError(t, err)
	run, err := lastRuns.Get(t.Context(), "alice", id)
	require.NoError(t, err)
	marks := run.SecretMarks
	require.Len(t, marks, 2)
	require.Equal(t, "x [REDACTED] [REDACTED] y", secretmark.Mask("x "+leased.MCPToken+" "+leased.EndpointKey+" y", marks))
}
