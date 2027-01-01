package runnercli

import (
	"testing"

	"github.com/i-am-hero-dev/agents/providers/claude/claudecli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// The CLI's result line, as stream-json writes it (field names checked on
// CLI 2.x): modelUsage per model with camelCase counts.
const resultLine = `{"type":"result","subtype":"success","total_cost_usd":0.75,` +
	`"modelUsage":{"claude-opus-5-5":{"inputTokens":10,"outputTokens":200,"cacheReadInputTokens":3000,"cacheCreationInputTokens":40,"costUSD":0.7},` +
	`"claude-haiku-5-5":{"inputTokens":5,"outputTokens":6,"costUSD":0.05}}}`

func TestResultModels(t *testing.T) {
	got := resultModels(claudecli.ParseStreamLine([]byte(resultLine)))
	require.Len(t, got, 2)
	assert.Equal(t, model.StepModel{Model: "claude-haiku-5-5", In: 5, Out: 6, USD: 0.05}, got[0], "sorted by name")
	assert.Equal(t, model.StepModel{Model: "claude-opus-5-5", In: 10, Out: 200, CacheRead: 3000, CacheWrite: 40, USD: 0.7}, got[1])

	assert.Nil(t, resultModels(claudecli.ParseStreamLine([]byte(`{"type":"result","total_cost_usd":1}`))), "older CLI: none")
	assert.Nil(t, resultModels(claudecli.ParseStreamLine([]byte(`{"type":"assistant"}`))))
	assert.Nil(t, resultModels(nil))
}

func TestStepTrail_ModelsAddUpPerModel(t *testing.T) {
	var tr stepTrail
	tr.begin("agent")
	one := resultModels(claudecli.ParseStreamLine([]byte(resultLine)))
	tr.addCost(0.75, one)
	before := tr.list()
	tr.addCost(0.75, one) // a second session of the same step
	tr.end(true, agentResult(0))
	got := tr.list()
	require.Len(t, got[0].Models, 2)
	assert.EqualValues(t, 400, got[0].Models[1].Out)
	assert.InDelta(t, 1.4, got[0].Models[1].USD, 1e-9)
	assert.EqualValues(t, 200, before[0].Models[1].Out, "an earlier copy is not changed later")
	assert.True(t, model.ValidSteps(got))

	tr.begin("verify")
	tr.addCost(0, one) // must never happen, but the hub would refuse it
	assert.False(t, model.ValidSteps(tr.list()), "tokens on a verify step are refused")
}
