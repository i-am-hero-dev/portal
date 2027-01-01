package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func usd(v float64) *float64 { return &v }

func TestCostOf(t *testing.T) {
	c := CostOf([]RunStep{
		{Name: "agent", Try: 1, Status: StepOK, CostUSD: usd(1.25)},
		{Name: "verify", Try: 1, Status: StepFailed},                // no agent: no price, not unknown
		{Name: "agent", Try: 2, Status: StepFailed},                 // killed: unknown
		{Name: "review", Try: 1, Status: StepOK, CostUSD: usd(0.5)}, // review sessions count too
		{Name: "agent", Try: 3, Status: StepRunning},                // not finished yet
		{Name: "verify", Try: 2, Status: StepOK, CostUSD: usd(9)},   // stored before the check: ignored
	})
	assert.InDelta(t, 1.75, c.USD, 1e-9)
	assert.Equal(t, 1, c.Unknown)
	assert.Equal(t, RunCost{}, CostOf(nil))
}

func TestCostOf_TokensPerModel(t *testing.T) {
	c := CostOf([]RunStep{
		{Name: "agent", Try: 1, Status: StepOK, Models: []StepModel{{Model: "a", Out: 10}, {Model: "b", Out: 1}}},
		{Name: "agent", Try: 2, Status: StepOK, Models: []StepModel{{Model: "a", Out: 5}}},
		{Name: "review", Try: 1, Status: StepOK},                                             // no tokens: unknown
		{Name: "agent", Try: 3, Status: StepRunning},                                         // not finished: not unknown
		{Name: "verify", Try: 1, Status: StepOK, Models: []StepModel{{Model: "a", Out: 99}}}, // ignored
	})
	assert.Equal(t, []StepModel{{Model: "a", Out: 15}, {Model: "b", Out: 1}}, c.Models)
	assert.Equal(t, 1, c.TokensUnknown)
}

// A hosted session has no steps: its price comes from its turns.
func TestRunCost_HostedSession(t *testing.T) {
	var h HostedState
	h.Apply(SessionEvent{Seq: 1, Kind: "text"}, time.Time{})
	h.Apply(SessionEvent{Seq: 2, Kind: "turn_end", Cost: 0.25}, time.Time{})
	h.Apply(SessionEvent{Seq: 2, Kind: "turn_end", Cost: 0.25}, time.Time{}) // a replay
	h.Apply(SessionEvent{Seq: 3, Kind: "turn_end", Cost: 0.5}, time.Time{})

	ended := &Run{State: RunCleaned, SessionHigh: 3, Hosted: h}
	assert.InDelta(t, 0.75, ended.Cost().USD, 1e-9)
	assert.Zero(t, ended.Cost().Unknown)

	begun := HostedState{Seq: 1, CostWhole: true}
	assert.Zero(t, (&Run{State: RunRunning, SessionHigh: 1, Hosted: begun}).Cost().Unknown, "its turn is not over")
	assert.Equal(t, 1, (&Run{State: RunCleaned, SessionHigh: 1, Hosted: begun}).Cost().Unknown, "ended without a price")
	assert.Zero(t, (&Run{State: RunFailed}).Cost().Unknown, "no agent worked")

	price := 2.0
	both := &Run{State: RunCleaned, SessionHigh: 3, Hosted: h, Steps: []RunStep{{Name: "agent", Status: StepOK, CostUSD: &price}}}
	assert.InDelta(t, 2, both.Cost().USD, 1e-9, "never counted twice")
}

// A session that was open while the hub was updated has turns the hub never
// summed: the price of its later turns must not pass for the whole.
func TestRunCost_SessionAcrossTheUpdateIsALowerBound(t *testing.T) {
	h := HostedState{Seq: 1} // the first turn ended before the update
	h.Apply(SessionEvent{Seq: 2, Kind: "turn_end", Cost: 0.13}, time.Time{})
	for _, state := range []string{RunRunning, RunCleaned} {
		c := (&Run{State: state, SessionHigh: 2, Hosted: h}).Cost()
		assert.InDelta(t, 0.13, c.USD, 1e-9)
		assert.Equal(t, 1, c.Unknown, state)
	}
}

func TestRunCost_TurnWithoutAPriceIsALowerBound(t *testing.T) {
	for _, bad := range []float64{0, -4, maxStepCostUSD + 1} {
		var h HostedState
		h.Apply(SessionEvent{Seq: 1, Kind: "turn_end", Cost: bad}, time.Time{})
		h.Apply(SessionEvent{Seq: 2, Kind: "turn_end", Cost: 0.5}, time.Time{})
		c := (&Run{State: RunCleaned, SessionHigh: 2, Hosted: h}).Cost()
		assert.InDelta(t, 0.5, c.USD, 1e-9)
		assert.Equal(t, 1, c.Unknown)
	}
}

// The runner reads the tokens of a Codex turn itself and sends them with it.
func TestRunCost_CodexTurn(t *testing.T) {
	used := []StepModel{{Model: "gpt-6.2-sol", In: 7, USD: 0.4}, {Model: "codex-auto-review", In: 3}}
	end := func(seq int64, kind string, partial bool) SessionEvent {
		return SessionEvent{Seq: seq, Kind: kind, Cost: SumUSD(used), Used: &TurnUsage{Models: used, CostPartial: partial}, Model: "gpt-6.2-sol"}
	}
	for name, c := range map[string]struct {
		rows    []SessionEvent
		usd     float64
		unknown int
	}{
		"a turn":                          {[]SessionEvent{end(1, "turn_end", false)}, 0.4, 0},
		"a part has no price":             {[]SessionEvent{end(1, "turn_end", true)}, 0.4, 1},
		"the exit repeats it":             {[]SessionEvent{end(1, "turn_end", false), end(2, "exited", false)}, 0.4, 0},
		"the turn never ended":            {[]SessionEvent{end(1, "exited", true)}, 0.4, 1},
		"an older hub kept only the cost": {[]SessionEvent{{Seq: 1, Kind: "turn_end", Cost: 0.4}, end(2, "exited", false)}, 0.4, 0},
	} {
		t.Run(name, func(t *testing.T) {
			var h HostedState
			for _, row := range c.rows {
				h.Apply(row, time.Time{})
			}
			got := (&Run{State: RunCleaned, SessionHigh: 2, Hosted: h}).Cost()
			assert.InDelta(t, c.usd, got.USD, 1e-9)
			assert.Equal(t, c.unknown, got.Unknown)
			if len(h.Usage) > 0 {
				assert.Equal(t, used, got.Models)
				assert.Zero(t, got.TokensUnknown)
			}
		})
	}
}
