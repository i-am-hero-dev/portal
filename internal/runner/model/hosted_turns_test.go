package model

import (
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
)

// A review has several turns, and each brings its own tokens. The one that breaks off
// brings them with the exit.
func TestHostedState_TheTokensOfSeveralTurns(t *testing.T) {
	var s HostedState
	seq := int64(0)
	add := func(kind agent.EventKind, usd float64) {
		seq++
		row := SessionEvent{Kind: string(kind), Seq: seq}
		if usd > 0 {
			row.Cost, row.Used = usd, &TurnUsage{Models: []StepModel{{Model: "m", In: 10, USD: usd}}}
		}
		s.Apply(row, time.Unix(0, 0))
	}
	add(agent.EventAccepted, 0)
	add(agent.EventTurnEnd, 0.4)
	add(agent.EventAccepted, 0)
	add(agent.EventTurnEnd, 0.1)
	add(agent.EventAccepted, 0)
	add(agent.EventStopped, 0)
	add(agent.EventExited, 0.2)
	assert.InDelta(t, 0.7, s.CostUSD, 1e-9)
	assert.Equal(t, int64(30), s.Usage[0].In)
	add(agent.EventExited, 0.7)
	assert.InDelta(t, 0.7, s.CostUSD, 1e-9, "an exit after the end of a turn adds nothing")

	// A turn that met a usage limit tells no tokens. When the session then ends, its
	// exit has them.
	add(agent.EventAccepted, 0)
	add(agent.EventTurnEnd, 0)
	add(agent.EventExited, 0.3)
	assert.InDelta(t, 1.0, s.CostUSD, 1e-9)
}
