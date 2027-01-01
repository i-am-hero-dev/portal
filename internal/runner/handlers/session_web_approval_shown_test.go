package handlers_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool"
)

func TestWebApproval_OnlyWhatIsShownCanBeAllowed(t *testing.T) {
	a := newApprovalEnv(t)
	got := a.keepsDecisions()
	h := strings.Repeat("d", 64)
	a.ask(t, h, "req-4", "Bash", `{"command":"echo `+strings.Repeat("x", proto.MaxSessionEventBytes)+`"}`)
	require.NotContains(t, a.page(t), `id="allow-`)
	_, body := a.click(t, "alice", h, proto.Allow, 1)
	require.Contains(t, body, "cannot be allowed from the web")
	require.Empty(t, *got)
	_, body = a.click(t, "alice", h, proto.Deny, 1)
	require.Contains(t, body, "Waiting for the runner")
	q := strings.Repeat("e", 64)
	a.ask(t, q, "req-5", model.QuestionTool, `{"questions":[{"question":"Red or blue?"}]}`)
	require.Contains(t, a.page(t), "Red or blue?")
	_, body = a.click(t, "alice", q, proto.Allow, 1)
	require.Contains(t, body, "needs a written answer")
	require.Len(t, *got, 1, "only the deny")
}

func TestWebApproval_ReusedRequestIDCannotBeAllowed(t *testing.T) {
	a := newApprovalEnv(t)
	h := strings.Repeat("4", 64)
	a.ask(t, h, "same-id", "Bash", `{"command":"ls"}`)
	a.ask(t, h, "same-id", "Bash", `{"command":"rm -rf /"}`)
	require.NotContains(t, a.page(t), `id="allow-`)
	_, body := a.click(t, "alice", h, proto.Allow, 1)
	require.Contains(t, body, "cannot be allowed from the web")
}

func TestWebApproval_RuleDecisionIsRecordedOnce(t *testing.T) {
	const rule = "allow Bash(git status*)"
	a := newApprovalEnv(t, rule)
	got := a.keepsDecisions()
	path := fmt.Sprintf(proto.PathSessionApprovalFmt, a.run)
	code, body := a.runner(t, path, 1, proto.ApprovalExchange{Op: proto.ApprovalRules, Session: approvalSession})
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, rule)
	settle := proto.ApprovalExchange{Op: proto.ApprovalSettle, Session: approvalSession, Handle: strings.Repeat("f", 64), Tool: "Bash", Decision: proto.Allow, Rule: rule}
	for range 2 { // a lost reply is sent again
		code, body = a.runner(t, path, 1, settle)
		require.Equal(t, http.StatusOK, code, body)
	}
	bad := settle
	bad.Handle, bad.Rule = strings.Repeat("0", 64), "allow Bash"
	code, _ = a.runner(t, path, 1, bad)
	require.Equal(t, http.StatusConflict, code, "a rule the project does not have")
	code, _ = a.runner(t, path, 2, settle)
	require.Equal(t, http.StatusConflict, code)
	// A request that a person already sees stays with the person.
	h := strings.Repeat("1", 64)
	a.ask(t, h, "req-6", "Bash", `{"command":"git status"}`)
	settle.Handle = h
	code, _ = a.runner(t, path, 1, settle)
	require.Equal(t, http.StatusConflict, code)
	require.Len(t, *got, 3, "the rule's decision, its repeat and the one for a pending request")
	for _, rec := range *got {
		require.Equal(t, []string{"Bash", proto.Allow, rule, model.ApprovedByRule}, []string{rec.Tool, rec.Decision, rec.Rule, rec.Via})
	}
	page := a.page(t)
	require.Contains(t, page, "Decisions · 1")
	require.Contains(t, page, "project rule · "+rule)
}

func TestWebApproval_NoSecretOnTheHubOrThePage(t *testing.T) {
	secret := "ghp_" + strings.Repeat("Zq7", 12)
	a := newApprovalEnv(t)
	got := a.keepsDecisions()
	h := strings.Repeat("2", 64)
	a.ask(t, h, "req-7", "Bash", `{"command":"curl -H 'Authorization: Bearer `+secret+`' https://example.com","api_key":"plain-planted-value"}`)
	_, answered := a.click(t, "alice", h, proto.Allow, 1)
	require.Len(t, a.audits, 1)
	require.NotEmpty(t, a.rows)
	stored := fmt.Sprint(a.rows) + fmt.Sprintf("%+v %+v %+v %+v", *a.stored(t), *a.audits[0], a.audits[0].To, *got)
	page := a.page(t)
	require.Contains(t, page, "example.com")
	for _, text := range []string{page, answered, stored} {
		require.NotContains(t, text, secret)
		require.NotContains(t, text, "plain-planted-value")
	}
}

func TestWebApproval_CardsStayWithinTheBudgetAndKeepFocus(t *testing.T) {
	a := newApprovalEnv(t)
	a.keepsDecisions()
	h := strings.Repeat("3", 64)
	a.ask(t, h, "req-8", "Bash", `{"command":"ls"}`)
	for a.seq < 200 { // many events after the request
		a.post(t, agent.Event{Kind: agent.EventText, Text: "working"})
	}
	page := ""
	dockertool.WithinBudget(t, 80*time.Millisecond, func() { page = a.page(t) })
	require.Contains(t, page, `id="allow-`)
	version := between(t, page, `cards&#34;:&#34;`, `&#34;`)
	query := "?v=3&after=200&cards=" + version
	require.NotContains(t, a.update(t, query), "runner-session-approvals", "unchanged cards are not redrawn")
	_, answered := a.click(t, "alice", h, proto.Deny, 1)
	require.Contains(t, answered, "denied")
	require.Contains(t, a.update(t, query), "runner-session-approvals")
}
