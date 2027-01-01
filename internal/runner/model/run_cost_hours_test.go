package model_test

import (
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func sumHours(hours []model.HourCost) (usd float64, tokens int64) {
	for _, h := range hours {
		usd += h.USD
		tokens += h.UnpricedTokens
	}
	return usd, tokens
}

func TestRun_CostHours_Steps(t *testing.T) {
	at := time.Date(2026, 12, 22, 9, 50, 0, 0, time.UTC)
	end := at.Add(20 * time.Minute)
	a, b, wrong := 1.5, 0.25, 9.0
	r := &model.Run{Steps: []model.RunStep{
		{Name: "agent", Status: model.StepOK, StartedAt: at, EndedAt: &end, CostUSD: &a},
		{Name: "verify", Status: model.StepOK, StartedAt: at, EndedAt: &end, CostUSD: &wrong},
		{Name: "review", Status: model.StepOK, StartedAt: at, CostUSD: &b},
		{Name: "agent", Status: model.StepFailed, StartedAt: at, EndedAt: &end, Models: []model.StepModel{{Model: "gpt", In: 5, Out: 6, CacheRead: 7, CacheWrite: 8}}},
		{Name: "agent", Status: model.StepRunning, StartedAt: at, Models: []model.StepModel{{Model: "gpt", In: 5}}},
	}}
	hours := r.CostHours()
	usd, tokens := sumHours(hours)
	assert.InDelta(t, r.Cost().USD, usd, 1e-9)
	assert.EqualValues(t, 26, tokens)
	require.Len(t, hours, 2)
	assert.Equal(t, at.Truncate(time.Hour).Add(time.Hour), hours[0].Hour, "a step counts when it ended")
	assert.Equal(t, at.Truncate(time.Hour), hours[1].Hour)
}

// Each turn of a hosted session counts in its own hour; a price from before
// the hours were kept counts when the run was created.
func TestRun_CostHours_Hosted(t *testing.T) {
	made := time.Date(2026, 12, 22, 8, 5, 0, 0, time.UTC)
	r := &model.Run{CreatedAt: made, UpdatedAt: made, SessionHigh: 3, Hosted: model.HostedState{CostUSD: 2, Seq: 1}}
	turn := func(seq int64, usd float64, at time.Time) {
		r.Hosted.Apply(model.SessionEvent{Seq: seq, Kind: string(agent.EventTurnEnd), Cost: usd}, at)
	}
	turn(2, 0.5, made.Add(time.Hour))
	turn(3, 0.25, made.Add(70*time.Minute))
	turn(3, 0.25, made.Add(5*time.Hour)) // a replay
	turn(4, 0, made.Add(6*time.Hour))    // no price

	hours := r.CostHours()
	usd, _ := sumHours(hours)
	assert.InDelta(t, r.Cost().USD, usd, 1e-9)
	assert.InDelta(t, 2.75, usd, 1e-9)
	require.Len(t, hours, 2)
	assert.Equal(t, made.Add(70*time.Minute), r.CostChangedAt())
}
