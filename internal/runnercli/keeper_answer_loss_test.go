package runnercli

import (
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host/hosttest"
	"github.com/stretchr/testify/require"
)

// The note about the loss that a retry answers can come after the retry looked
// at the log. It is not a loss of the new agent; what comes later is.
func TestAnswerLoss(t *testing.T) {
	t.Parallel()
	s := hosttest.New("a")
	add := func(kind agent.EventKind) int64 {
		s.Log().Append(agent.Event{Kind: kind})
		return s.Log().Last()
	}
	f := &followed{s: s, held: add(agent.EventExited)}
	seen := f.held
	f.answerLoss()
	require.Equal(t, seen, f.held, "an agent that still runs is only released: no note")

	late := add(agent.EventIntervention)
	add(agent.EventRecovered) // a try that found the lock taken
	note := add(agent.EventRecovered)
	add(agent.EventStarted)
	died := add(agent.EventExited)
	f.answerLoss()
	require.Equal(t, note, f.held)
	require.LessOrEqual(t, late, f.held)
	require.Greater(t, died, f.held)
}
