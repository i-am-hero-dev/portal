package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// judgeHub is what a ledger answers from: the rules, and what the judge recorded.
type judgeHub struct {
	mu       sync.Mutex
	rules    []string
	off      bool  // no judge for this run
	broken   error // recording fails
	recorded []proto.ApprovalExchange
}

func (h *judgeHub) ledger(t *testing.T) *mocks.JudgeLedger {
	t.Helper()
	m := mocks.NewJudgeLedger(t)
	m.EXPECT().SessionApprovals(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.approvals).Maybe()
	return m
}

func (h *judgeHub) approvals(_ context.Context, _ string, q *proto.ApprovalExchange) (proto.ApprovalReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if q.Op == proto.ApprovalRules {
		r := proto.ApprovalReply{Rules: h.rules, Judge: &proto.JudgeTask{Title: "Fix the shop", Text: "Prices"}}
		if h.off {
			r.Judge = nil
		}
		return r, nil
	}
	if h.broken != nil {
		return proto.ApprovalReply{}, h.broken
	}
	h.recorded = append(h.recorded, *q)
	return proto.ApprovalReply{}, nil
}

func (h *judgeHub) decisions() []proto.ApprovalExchange {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.recorded
}

func openTestDoor(t *testing.T, hub *judgeHub, ask func(ctx context.Context) (string, error)) (h *HandsOn, socket string) {
	t.Helper()
	h = &HandsOn{status: "blocked"}
	d := &judgeDoor{
		hub: hub.ledger(t), run: &proto.Run{ID: runA, LeaseEpoch: 1}, session: "s", folder: t.TempDir(), busy: h.judging,
		judge: &judge{Ask: func(ctx context.Context, _, _, _ string) (string, error) { return ask(ctx) }},
	}
	require.NoError(t, d.open(t.Context()))
	t.Cleanup(d.close)
	return h, filepath.Join(d.dir, "judge.sock")
}

func hookInput(t *testing.T, tool string, input any) *bytes.Reader {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"session_id": "s", "hook_event_name": "PermissionRequest", "model": "claude-opus-5-6", "tool_name": tool, "tool_input": input})
	require.NoError(t, err)
	return bytes.NewReader(raw)
}

func TestJudgeDoor_AnswersTheHook(t *testing.T) {
	says := func(decision string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) {
			return `{"decision":"` + decision + `","reason":"because"}`, nil
		}
	}
	fails := func(context.Context) (string, error) { return "", errors.New("no network") }
	cmd := func(c string) any { return map[string]string{"command": c} }
	for name, tc := range map[string]struct {
		hub      *judgeHub // nil = an ordinary one
		tool     string
		input    any
		ask      func(context.Context) (string, error)
		behavior string // "" = the dialog stays
		decision string // "" = nothing recorded
	}{
		"commit":                  {tool: "Bash", input: cmd("git commit -m x"), ask: says("allow"), behavior: "allow", decision: model.Allow},
		"delete outside":          {tool: "Bash", input: cmd("rm -rf ~/x"), ask: says("deny"), behavior: "deny", decision: model.Deny},
		"push to main":            {tool: "Bash", input: cmd("git push origin main"), ask: says("ask"), decision: model.AskOwner},
		"the judge fails":         {tool: "Bash", input: cmd("ls"), ask: fails, decision: model.AskOwner},
		"a plan is the owner's":   {tool: "ExitPlanMode", input: cmd(""), ask: says("allow"), decision: model.AskOwner},
		"iamhero's own tool":      {tool: "mcp__plugin_iamhero_iamhero__get_task", input: cmd(""), ask: fails, behavior: "allow", decision: model.Allow},
		"a deny rule comes first": {hub: &judgeHub{rules: []string{"deny Bash(make *)"}}, tool: "Bash", input: cmd("make all"), ask: says("allow"), behavior: "deny", decision: model.Deny},
		"a rule nobody can read":  {hub: &judgeHub{rules: []string{"never Bash"}}, tool: "Bash", input: cmd("ls"), ask: says("allow")},
		"not recorded":            {hub: &judgeHub{broken: errors.New("away")}, tool: "Bash", input: cmd("ls"), ask: says("allow")},
		"no judge for this run":   {hub: &judgeHub{off: true}, tool: "Bash", input: cmd("ls"), ask: says("allow")},
	} {
		t.Run(name, func(t *testing.T) {
			hub := tc.hub
			if hub == nil {
				hub = &judgeHub{}
			}
			h, socket := openTestDoor(t, hub, tc.ask)
			var out bytes.Buffer
			require.NoError(t, PermissionJudge(t.Context(), socket, hookInput(t, tc.tool, tc.input), &out))
			if tc.behavior == "" {
				require.Empty(t, out.String())
				require.True(t, h.Waiting(), "the owner is asked")
			} else {
				require.Contains(t, out.String(), `"behavior":"`+tc.behavior+`"`)
				require.False(t, h.Waiting())
			}
			got := hub.decisions()
			if tc.decision == "" {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			require.Equal(t, tc.decision, got[0].Decision)
			require.Len(t, got[0].Handle, 64)
			require.NotEmpty(t, got[0].Reason)
		})
	}
}

// While the judge looks, the task does not say "waiting for you"; when the
// owner answers in the terminal first, the judge's answer is not recorded.
func TestJudgeDoor_OwnerIsFaster(t *testing.T) {
	hub, asked, ended := &judgeHub{}, make(chan struct{}), make(chan struct{})
	h, socket := openTestDoor(t, hub, func(ctx context.Context) (string, error) {
		close(asked)
		<-ctx.Done()
		close(ended)
		return `{"decision":"allow","reason":"late"}`, nil
	})
	raw, err := json.Marshal(hookRequest{Model: "claude-opus-5-6", Tool: "Bash", Input: json.RawMessage(`{"command":"ls"}`)})
	require.NoError(t, err)
	conn := dialUnix(t, socket)
	_, err = conn.Write(append(raw, '\n'))
	require.NoError(t, err)
	<-asked
	require.False(t, h.Waiting())
	require.NoError(t, conn.Close())
	<-ended
	require.Eventually(t, h.Waiting, 15*time.Second, 5*time.Millisecond)
	require.Empty(t, hub.decisions())
}

func TestPermissionJudge_NoRunner(t *testing.T) {
	var out bytes.Buffer
	require.Error(t, PermissionJudge(t.Context(), filepath.Join(t.TempDir(), "x"), hookInput(t, "Bash", nil), &out))
	require.Empty(t, out.String(), "the dialog stays")
}

func TestHandsOn_StartsWithTheHook(t *testing.T) {
	fh := &fakeHerdr{}
	h := &HandsOn{Herdr: &Herdr{Run: fh.run}, Run: &proto.Run{ID: runA, TaskKey: "DEMO-1"}, Folder: "/x", SessionID: "0a1b2c3d-1111-4222-8333-444455556666", Poll: time.Millisecond, Judge: &judge{}, Hub: (&judgeHub{}).ledger(t)}
	done, _, err := h.Start(t.Context())
	require.NoError(t, err)
	<-done
	require.Contains(t, fh.joined(), `permission-judge`)
	require.Contains(t, fh.joined(), `PermissionRequest`)
}
