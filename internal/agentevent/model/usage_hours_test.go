package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// The hours of each task add up to its session spend, answer by answer.
func TestUsageByHour_AddsUpToTheTaskSpend(t *testing.T) {
	one, two := bson.NewObjectID(), bson.NewObjectID()
	start := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	mid := start.Add(2 * time.Hour)
	ivs := []model.Interval{
		{SessionID: "s", TaskID: one, From: start, To: &mid},
		{SessionID: "s", TaskID: two, From: mid},
	}
	usage := make([]model.UsageEntry, 0, 41)
	for i := range 40 {
		u := model.UsageEntry{At: start.Add(time.Duration(i*7-20) * time.Minute), Model: "claude-opus-5-6",
			Tokens: model.Tokens{In: 1000, Out: int64(100 * i), CacheRead: 50_000}}
		if i%5 == 0 {
			u.Model = "gpt-unknown"
		}
		usage = append(usage, u)
	}
	// Called in the last seconds before the second claim: both tasks have it.
	usage = append(usage, model.UsageEntry{At: mid.Add(-2 * time.Second), Model: "claude-opus-5-6", Tokens: model.Tokens{Out: 7}})

	hours := model.UsageByHour(usage, ivs)
	for _, id := range []bson.ObjectID{one, two} {
		want := model.SumTaskUsage([]model.SessionUsage{{SessionID: "s", Known: true, Usage: usage}}, model.TaskIntervals(ivs, id))
		var usd float64
		var tokens, wantTokens int64
		seen := map[time.Time]bool{}
		var parts []model.ModelTokens
		for _, h := range hours {
			if h.TaskID != id {
				continue
			}
			require.False(t, seen[h.Hour], "one row per hour")
			seen[h.Hour] = true
			assert.Equal(t, h.Hour.Truncate(time.Hour), h.Hour)
			usd += h.USD
			parts = append(parts, h.Models...)
			tokens += h.UnpricedTokens
		}
		for _, m := range want.Models {
			if !m.Priced {
				wantTokens += m.In + m.Out + m.CacheRead
			}
		}
		var summed model.TaskUsage
		summed.SetModels(parts)
		assert.InDelta(t, want.USD, summed.USD, 1e-9)
		assert.Equal(t, want.UnpricedAnswers, summed.UnpricedAnswers)
		require.Len(t, summed.Models, len(want.Models))
		for i := range want.Models {
			assert.Equal(t, want.Models[i].Tokens, summed.Models[i].Tokens)
			assert.Equal(t, want.Models[i].Answers, summed.Models[i].Answers)
		}
		require.Positive(t, want.USD)
		assert.InDelta(t, want.USD, usd, 1e-9)
		assert.Equal(t, wantTokens, tokens)
	}
	assert.Empty(t, model.UsageByHour(usage, nil), "no task, no spend")
}
