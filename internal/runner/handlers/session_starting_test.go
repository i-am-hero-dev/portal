package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
)

// Between "running" and the runner opening the command list the page says
// that the agent is starting; Send appears by a refresh that leaves the text.
func TestWebSend_WhileTheAgentStarts(t *testing.T) {
	a := newApprovalEnv(t)
	a.open = false
	page := a.page(t)
	require.Contains(t, page, "The agent is starting. You can send in a few seconds.")
	require.Contains(t, page, `id="session-message-text"`)
	require.NotRegexp(t, `<button[^>]*id="session-send-button"`, page)
	version := between(t, page, `sent&#34;:&#34;`, `&#34;`)

	a.commands.EXPECT().Commands(a.underLease(), a.theRun(), mock.MatchedBy(func(q *proto.CommandRequest) bool {
		return q.Op == proto.CommandEnqueue && q.Kind == proto.CommandSteer && q.Text == "too early" && q.By == "alice"
	})).Return(proto.CommandReply{}, runner.ErrSessionStarting).Once()
	code, body := a.send(t, "alice", "messages", hex(), "too early", 1)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "The agent is starting. Nothing was sent. Send it again in a few seconds.")
	require.Contains(t, body, ">too early</textarea>")
	require.NotContains(t, body, ">queued<")

	a.open = true // the runner opened the list
	redrawn := a.refresh(t, version)
	require.Regexp(t, `<button[^>]*id="session-send-button"`, redrawn)
	require.Contains(t, redrawn, "You can send now.", "said to a screen reader")
	require.NotContains(t, a.refresh(t, between(t, a.page(t), `sent&#34;:&#34;`, `&#34;`)), "You can send now.", "only once")
	require.NotContains(t, redrawn, `id="session-message-text"`, "a refresh leaves what is being written")

	a.queues(t)
	_, body = a.send(t, "alice", "messages", hex(), "now", 1)
	require.Contains(t, body, ">queued<")
}
