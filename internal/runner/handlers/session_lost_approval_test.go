package handlers_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// resumed is what the store writes when a keeper takes the session back.
func (a *approvalEnv) resumed(t *testing.T) {
	t.Helper()
	a.state(proto.CommandExecuted)
	a.set(t, bson.E{Key: "keeperIssue", Value: ""}, bson.E{Key: "state", Value: model.RunRunning}, bson.E{Key: "sessionApprovals.pending", Value: []model.SessionApproval{}})
}

// retryInApprovals presses the Retry that stands next to the requests.
func (a *approvalEnv) retryInApprovals(t *testing.T, id string) string {
	t.Helper()
	code, body := a.do(t, pageReq("/runner-sessions/"+a.run+"/retry", url.Values{"id": {id}, "epoch": {"1"}, "from": {"approvals"}}, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	return body
}

// The agent dies while its request waits: nobody is asked to answer it, and
// Retry stands next to it. The agent that comes back asks anew.
func TestWebApproval_AgentStoppedWhileItWaited(t *testing.T) {
	a := newApprovalEnv(t)
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	a.ask(t, first, "req-1", "Bash", `{"command":"make release"}`)
	require.Contains(t, a.page(t), "1 waiting for you")

	a.post(t, agent.Event{Kind: agent.EventExited, Time: utc.Now(), Err: "agent exited with code 137"})
	a.loseAgentAs(t, model.KeeperBlocked)
	page := a.page(t)
	require.NotContains(t, page, "1 waiting for you")
	require.Contains(t, page, "· agent stopped")
	require.Contains(t, page, "make release", "what it wanted stays readable")
	require.NotContains(t, page, `value="allow"`)
	require.Contains(t, page, `aria-describedby="approvals-retry-why`)
	require.Contains(t, page, `id="session-retry-button"`)

	a.takesNoAnswer(first) // the store writes nothing for a lost agent
	a.keepsDecisions()
	_, body := a.click(t, "alice", first, model.Allow, 1)
	require.Contains(t, body, "This request is over", "a card drawn before the loss")

	a.queues(t)
	press := hex()
	body = a.retryInApprovals(t, press)
	require.True(t, strings.HasPrefix(strings.TrimSpace(body), "<section"), "the pressed panel is the answer itself")
	require.Equal(t, 2, strings.Count(body, "Retry is on its way"), "both places say it")
	require.NotContains(t, body, `aria-describedby="approvals-retry-why`)
	a.refuses("A retry is already on its way.")
	body = a.retryInApprovals(t, hex())
	require.Equal(t, 1, strings.Count(body, "A retry is already on its way."), "said once, where it was pressed")
	require.Contains(t, body, `<p id="session-say" hx-swap-oob="innerHTML"></p>`, "a refusal is not announced as news")

	a.resumed(t)
	page = a.page(t)
	require.NotContains(t, page, "make release</", "the request of the lost agent is over")
	require.NotContains(t, page, "1 waiting for you")
	require.NotContains(t, page, `id="approvals-retry"`)
	body = a.retryInApprovals(t, hex())
	require.Contains(t, body, `id="approvals-retry-button" class="t-form-error"`, "a late press is refused in the panel, not silently")

	a.ask(t, second, "req-2", "Bash", `{"command":"make release"}`)
	require.Contains(t, a.page(t), "1 waiting for you")
	code, body := a.click(t, "alice", second, model.Allow, 1)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "Waiting for the runner to pass it on")
}

// Only the connection to the agent broke. The page does not say that the agent
// stopped, and after Retry the same request is back and can be answered.
func TestWebApproval_ConnectionLostWhileItWaited(t *testing.T) {
	a := newApprovalEnv(t)
	a.queues(t)
	handle := strings.Repeat("a", 64)
	a.ask(t, handle, "req-1", "Bash", `{"command":"make release"}`)
	a.loseAgent(t)
	page := a.page(t)
	require.Contains(t, page, "· connection lost")
	require.Contains(t, page, "you can answer it here after a Retry")
	for _, wrong := range []string{"1 waiting for you", "· agent stopped", "agent process stopped", "This request is over", `value="allow"`} {
		require.NotContains(t, page, wrong)
	}

	a.takesNoAnswer(handle)
	a.keepsDecisions()
	_, body := a.click(t, "alice", handle, model.Allow, 1)
	require.Contains(t, body, "The connection to the agent is lost. Nothing was sent.", "a card drawn before the loss")
	require.NotContains(t, body, "no longer waiting")

	require.Contains(t, a.retryInApprovals(t, hex()), "Retry is on its way")
	a.resumed(t)
	a.ask(t, handle, "req-1", "Bash", `{"command":"make release"}`)
	require.Contains(t, a.page(t), "1 waiting for you")
	code, body := a.click(t, "alice", handle, model.Allow, 1)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "Waiting for the runner to pass it on")

	// Lost again before the runner took the answer: it still counts.
	a.loseAgent(t)
	require.Contains(t, a.page(t), "it is passed on after a Retry")
}
