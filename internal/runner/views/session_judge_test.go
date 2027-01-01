package views

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/utc"
)

func TestApprovals_Judge(t *testing.T) {
	const payload = `<script>alert(1)</script>`
	now := utc.Now()
	r := &model.Run{State: model.RunRunning, KeeperSession: true, ApprovalLog: []model.ApprovalRecord{
		{Handle: "a", Tool: "Bash", Decision: model.Allow, Via: model.ApprovedByJudge, Rule: "claude-sonnet-5-6 · \u202e" + payload},
	}}
	html := func(cards ...service.ApprovalCard) string {
		d := ApprovalsOf(&service.SessionSnapshot{Run: r, Cards: cards}, "alice")
		var buf bytes.Buffer
		require.NoError(t, SessionApprovals(d, false).Render(t.Context(), &buf))
		return buf.String()
	}
	out := html(service.ApprovalCard{SessionApproval: model.SessionApproval{Handle: "b", Tool: "Bash", Reason: "sonnet · " + payload}, Input: `{}`, Complete: true})
	require.Contains(t, out, "The judge left it to you: sonnet")
	require.Contains(t, out, "judge · claude-sonnet-5-6")
	require.NotContains(t, out, payload)

	r.Mode, r.KeeperSession = model.ModeHandsOn, false
	r.ApprovalLog = append(r.ApprovalLog, model.ApprovalRecord{Handle: "c", Tool: "Bash", Decision: model.AskOwner, Via: model.ApprovedByJudge, Rule: "sonnet · " + payload})
	require.NotContains(t, html(), "waiting in the terminal", "answered there")
	r.State, r.WaitingAt, r.TaskKey, r.RunnerName = model.RunWaiting, &now, "DEMO-1", "studio"
	require.NotContains(t, html(), "waiting in the terminal", "an old one")
	r.ApprovalLog[1].At = now
	out = html()
	require.Contains(t, out, "1 waiting in the terminal")
	require.Contains(t, out, "left to you")
	require.Contains(t, out, "Answer in the DEMO-1 terminal on studio")
	require.NotContains(t, out, "\u202e")
	require.NotContains(t, out, payload)
}
