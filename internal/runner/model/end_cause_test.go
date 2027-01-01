package model

import (
	"encoding/json"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/utc"
)

func trailRow(seq int64, request string, e agent.Event) SessionEvent {
	raw, _ := json.Marshal(e) //nolint:errchkjson // a test value
	return SessionEvent{Seq: seq, Kind: string(e.Kind), Request: request, Payload: string(raw)}
}

func ask(seq int64, id, tool string) SessionEvent {
	return trailRow(seq, id, agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: id, Tool: tool, Input: []byte(`"secret-token"`)}})
}

func done(seq int64, id, outcome string) SessionEvent {
	return trailRow(seq, id, agent.Event{Kind: agent.EventApprovalDone, Approval: &agent.Approval{ID: id, Outcome: outcome}})
}

func turnEnd(seq int64, failed bool) SessionEvent {
	return trailRow(seq, "", agent.Event{Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{IsError: failed}})
}

func TestEndCause(t *testing.T) {
	const bash = "it waited for a person to allow the tool Bash, and nobody answered"
	const none = "its session ended without one"
	const unnamed = "it waited for a person to allow a tool, and nobody answered"
	limit := &LimitWait{Until: utc.Now()}
	cut := ask(1, "a", "Bash")
	cut.Truncated, cut.Payload = true, cut.Payload[:20]
	short := done(2, "a", "cancelled")
	short.Truncated, short.Payload = true, `{"kind":"approval_done","approval":{"id":"a","tool":"Write","outcome":"cancelled"}}`
	going := trailRow(4, "", agent.Event{Kind: agent.EventStarted})
	answered := Run{Approvals: ApprovalSlot{Pending: []SessionApproval{{Request: "a", Decision: Allow}}}}
	judged := Run{Approvals: ApprovalSlot{Left: []string{"a"}}}
	const byJudge = "the judge left its request for the tool Bash to a person, and nobody answered"
	long := cut
	long.Tool = "Bash"
	tests := []struct {
		name  string
		run   Run
		trail []SessionEvent
		want  string
	}{
		{name: "open at the end", trail: []SessionEvent{ask(1, "a", "Bash")}, want: bash},
		{name: "the judge left it", run: judged, trail: []SessionEvent{ask(1, "a", "Bash")}, want: byJudge},
		{name: "the judge left another one", run: judged, trail: []SessionEvent{ask(1, "b", "Bash")}, want: bash},
		{name: "cut, the name is kept beside", trail: []SessionEvent{long}, want: bash},
		{name: "cancelled, then the turn failed", trail: []SessionEvent{ask(1, "a", "Bash"), done(2, "a", "cancelled"), turnEnd(3, true)}, want: bash},
		{name: "timed out", trail: []SessionEvent{ask(1, "a", "Bash"), done(2, "a", "timeout")}, want: bash},
		{name: "rows out of order", trail: []SessionEvent{done(2, "a", "allow"), ask(1, "a", "Bash")}, want: none},
		{name: "allowed", trail: []SessionEvent{ask(1, "a", "Bash"), done(2, "a", "allow")}, want: none},
		{name: "denied", trail: []SessionEvent{ask(1, "a", "Bash"), done(2, "a", "deny")}, want: none},
		{name: "another one answered", trail: []SessionEvent{ask(1, "a", "Bash"), ask(2, "b", "Write"), done(3, "b", "allow")}, want: bash},
		{name: "the agent went on", trail: []SessionEvent{ask(1, "a", "Bash"), done(2, "a", "cancelled"), turnEnd(3, false)}, want: none},
		{name: "input cut off", trail: []SessionEvent{cut}, want: unnamed},
		{name: "the end names what the cut request could not", trail: []SessionEvent{cut, short, turnEnd(3, true)}, want: "it waited for a person to allow the tool Write, and nobody answered"},
		{name: "a later turn failed for another reason", trail: []SessionEvent{ask(1, "a", "Bash"), done(2, "a", "cancelled"), turnEnd(3, true), turnEnd(5, true)}, want: none},
		{name: "the session went on after the failed turn", trail: []SessionEvent{ask(1, "a", "Bash"), done(2, "a", "cancelled"), turnEnd(3, true), going}, want: none},
		{name: "a message within the turn changes nothing", trail: []SessionEvent{ask(1, "a", "Bash"), going}, want: bash},
		{name: "answered, the end never came", run: answered, trail: []SessionEvent{trailRow(1, RequestHash("a"), agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: "a", Tool: "Bash"}})}, want: none},
		{name: "a name that is no tool", trail: []SessionEvent{ask(1, "a", "Bash `rm`\n@all")}, want: unnamed},
		{name: "the request beats the limit", run: Run{State: RunFailed, Limit: limit}, trail: []SessionEvent{ask(1, "a", "Bash")}, want: bash},
		{name: "usage limit", run: Run{State: RunFailed, Limit: limit, Reason: "usage limit: resets 5pm"}, want: "its login was at the usage limit: resets 5pm"},
		{name: "lease expired", run: Run{KeeperIssue: KeeperExpired}, want: "its computer was lost"},
		{name: "agent lost, the computer is not", run: Run{KeeperIssue: KeeperLost, Reason: "its runner lost contact with the agent"}, want: "its runner lost contact with the agent"},
		{name: "another reason", run: Run{Reason: "not started: no repo"}, want: "not started: no repo"},
		{name: "nothing known", want: none},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EndCause(&tc.run, tc.trail)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "secret-token")
		})
	}
}
