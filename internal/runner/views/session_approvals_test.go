package views

import (
	"bytes"
	"html"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
)

func TestApprovals_LostAgent(t *testing.T) {
	const retry, over = `aria-describedby="approvals-retry-why`, "This request is over"
	open := model.SessionApproval{Handle: "aa", Tool: "Bash"}
	lost := func(r *model.Run) { r.KeeperIssue = model.KeeperLost }
	answered := open
	answered.Decision = model.Allow
	for name, tc := range map[string]struct {
		change   func(*model.Run)
		request  model.SessionApproval
		offline  bool
		has, not []string
	}{
		"alive":                      {func(r *model.Run) { r.KeeperIssue = "" }, open, false, []string{"1 waiting for you", "Allow once"}, []string{"approvals-retry\"", over}},
		"lost":                       {func(*model.Run) {}, open, false, []string{"· agent stopped", over, retry}, []string{"waiting for you<", `value="allow"`}},
		"machine away":               {func(*model.Run) {}, open, true, []string{"· agent stopped", over}, []string{"You can answer when it is back", retry}},
		"out of reach":               {lost, open, false, []string{"· connection lost", "you can answer it here after a Retry", "Retry connects to the agent again", retry}, []string{"waiting for you<", `value="allow"`, "· agent stopped", "agent is gone", over}},
		"out of reach, machine away": {lost, open, true, []string{"· connection lost", "you can answer it here after a Retry"}, []string{"You can answer when it is back", over, retry}},
		"out of reach, answered":     {lost, answered, false, []string{"The connection to the agent is lost, and nobody confirmed", "it is passed on after a Retry"}, []string{"The agent is gone", "Waiting for the runner to pass it on"}},
		"no way back":                {func(r *model.Run) { r.KeeperIssue = model.CodexLost }, open, false, []string{"· session cannot go on", over}, []string{"after a Retry", "connection lost", retry, `value="allow"`}},
		"codex":                      {func(r *model.Run) { r.KeeperIssue, r.Pipeline = model.KeeperLost, model.CodexPipeline }, open, false, []string{"· session cannot go on", over}, []string{"after a Retry", "connection lost", retry}},
		"answered late":              {func(*model.Run) {}, answered, false, []string{"nobody confirmed that this answer reached it"}, []string{"Waiting for the runner to pass it on"}},
	} {
		r := &model.Run{State: model.RunRunning, KeeperSession: true, KeeperIssue: model.KeeperBlocked}
		tc.change(r)
		d := ApprovalsOf(&service.SessionSnapshot{Run: r, Offline: tc.offline, Cards: []service.ApprovalCard{{SessionApproval: tc.request, Input: `{}`, Complete: true}}}, "alice")
		var buf bytes.Buffer
		require.NoError(t, SessionApprovals(d, false).Render(t.Context(), &buf), name)
		for _, s := range tc.has {
			require.Contains(t, buf.String(), s, name)
		}
		for _, s := range tc.not {
			require.NotContains(t, buf.String(), s, name)
		}
	}
}

// An open page is redrawn when the agent is lost and when Retry was pressed.
func TestApprovals_VersionFollowsRetry(t *testing.T) {
	s := &service.SessionSnapshot{Run: &model.Run{State: model.RunRunning, KeeperSession: true}, Cards: []service.ApprovalCard{{SessionApproval: model.SessionApproval{Handle: "aa"}}}}
	version := func() string { d := ApprovalsOf(s, "alice"); return d.Version() }
	alive := version()
	s.Run.KeeperIssue = model.KeeperLost
	lost := version()
	require.NotEqual(t, alive, lost)
	d := ApprovalsOf(s, "alice")
	require.NotContains(t, d.said(), "stopped")
	s.Run.KeeperIssue = model.KeeperBlocked
	require.NotEqual(t, lost, version(), "the agent turned out to have stopped")
	d = ApprovalsOf(s, "alice")
	require.Contains(t, d.said(), "The agent stopped")
	s.Run.KeeperIssue = model.KeeperLost
	s.Sent = []proto.SessionCommand{{Kind: proto.CommandRetry, State: proto.CommandQueued}}
	pressed := version()
	require.NotEqual(t, lost, pressed)
	s.Offline = true
	require.NotEqual(t, pressed, version())
}

// While an answer is on its way neither button can be pressed.
func TestApprovals_BothButtonsAreOffDuringTheRequest(t *testing.T) {
	d := ApprovalsOf(&service.SessionSnapshot{Run: &model.Run{State: model.RunRunning, KeeperSession: true},
		Cards: []service.ApprovalCard{{SessionApproval: model.SessionApproval{Handle: "aa", Tool: "Bash"}, Input: `{}`, Complete: true}}}, "alice")
	var buf bytes.Buffer
	require.NoError(t, SessionApprovals(d, false).Render(t.Context(), &buf))
	page := html.UnescapeString(buf.String())
	require.Contains(t, page, `hx-disabled-elt="find [value="allow"], find [value="deny"]"`)
	for _, value := range []string{model.Allow, model.Deny} {
		require.Equal(t, 1, strings.Count(page, `name="decision" value="`+value+`"`), value)
	}
}
