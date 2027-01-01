package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

const ownRule = "allow mcp__iamhero__get_task"

func (a *approvalEnv) rules(t *testing.T) []string {
	t.Helper()
	code, body := a.runner(t, fmt.Sprintf(proto.PathSessionApprovalFmt, a.run), 1, proto.ApprovalExchange{Op: proto.ApprovalRules, Session: approvalSession})
	require.Equal(t, http.StatusOK, code, body)
	var reply proto.ApprovalReply
	require.NoError(t, json.Unmarshal([]byte(body), &reply))
	return reply.Rules
}

func (a *approvalEnv) settle(t *testing.T, handle, tool, rule string) (code int, body string) {
	t.Helper()
	return a.runner(t, fmt.Sprintf(proto.PathSessionApprovalFmt, a.run), 1,
		proto.ApprovalExchange{Op: proto.ApprovalSettle, Session: approvalSession, Handle: handle, Tool: tool, Decision: proto.Allow, Rule: rule})
}

func TestOwnTools_AnOrchestratorsRunUsesThemWithoutAPerson(t *testing.T) {
	const deny, allow = "deny mcp__iamhero__delete_page", "allow Bash(git status*)"
	a := newApprovalEnv(t, deny, allow)
	got := a.keepsDecisions()
	a.startedByOrchestrator(t)
	rules := a.rules(t)
	require.Equal(t, []string{deny, allow}, rules[:2], "the project's rules come first")
	require.Contains(t, rules, ownRule)
	require.NotContains(t, strings.Join(rules, "\n"), "hold_commit")

	for range 2 { // the second time as if the first reply was lost
		code, body := a.settle(t, strings.Repeat("a", 64), "mcp__iamhero__get_task", ownRule)
		require.Equal(t, http.StatusOK, code, body)
	}
	code, _ := a.settle(t, strings.Repeat("d", 64), "Bash", ownRule)
	require.Equal(t, http.StatusConflict, code, "the rule of one tool settles no other")
	code, body := a.settle(t, strings.Repeat("b", 64), "Bash", allow)
	require.Equal(t, http.StatusOK, code, body)
	vias := []string{}
	for _, rec := range *got {
		vias = append(vias, rec.Via)
	}
	require.Equal(t, []string{model.ApprovedOwnTools, model.ApprovedOwnTools, model.ApprovedByRule}, vias, "the other tool's rule never gets to the store")
	require.Contains(t, a.page(t), model.ApprovedOwnTools)
}

func TestOwnTools_APersonsRunStillAsks(t *testing.T) {
	a := newApprovalEnv(t)
	require.Empty(t, a.rules(t))
	code, _ := a.settle(t, strings.Repeat("c", 64), "mcp__iamhero__get_task", ownRule)
	require.Equal(t, http.StatusConflict, code)
}
