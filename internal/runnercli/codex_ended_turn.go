package runnercli

import (
	"time"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/pkg/utc"
)

// noEnd is why a session is given up whose turn ended without a trace.
const noEnd = "the runner restarted while Codex worked, and Codex's files do not say how the turn ended"

// endWait is how long the file may take to show the end. Sessions are adopted one by one.
const endWait = time.Second

// usedUp is what Codex says of a turn that its usage limit ended. Its file has no such text,
// only that the login was used up.
const usedUp = "You've hit your usage limit."

// endedTurn tells of a turn that ended while no runner listened, for example during an
// update of the runner. Codex reports an end once, but keeps the answer in its files.
func (s *hostedCodex) endedTurn() {
	thread, err := codexThread(s)
	for end := utc.Now().Add(endWait); err == nil && !thread.Ended && utc.Now().Before(end); {
		time.Sleep(50 * time.Millisecond) // the file may be a moment behind
		thread, err = codexThread(s)
	}
	if err != nil {
		s.Log().Append(agent.Event{Kind: agent.EventExited, Err: noEnd + ": " + err.Error()})
		return
	}
	if !thread.Ended {
		s.Log().Append(agent.Event{Kind: agent.EventExited, Err: noEnd})
		return
	}
	if s.passes != nil {
		s.passes.again = thread.Turns <= s.passes.Turns
	}
	ev := agent.Event{Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{IsError: thread.Answer == "", Text: thread.Answer}}
	if ev.Turn.IsError && !thread.Aborted && !thread.UsedUpUntil.IsZero() {
		ev.Err = usedUp
	}
	s.Log().Append(ev)
}
