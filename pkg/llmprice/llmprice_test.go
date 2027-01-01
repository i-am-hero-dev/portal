package llmprice_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/llmprice"
)

func TestNormalize(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"claude-opus-5-5", "claude-opus-5-5"},
		{"claude-haiku-4-5-20251001", "claude-haiku-4-5"},
		{"us.anthropic.claude-sonnet-5-5", "claude-sonnet-5-5"},
		{"anthropic.claude-opus-4-8", "claude-opus-4-8"},
		{"claude-opus-5-5[1m]", "claude-opus-5-5"},
		{"claude-opus-4-5@20251101", "claude-opus-4-5"},
		{"  Claude-Opus-5\n", "claude-opus-5"},
		{"claude-opus-5-5-20260401-something", "claude-opus-5-5-20260401-something"},
	} {
		assert.Equal(t, c.want, llmprice.Normalize(c.in), c.in)
	}
}

func TestCost(t *testing.T) {
	const eps = 1e-9
	// Opus 5.5: $4 in, $20 out, $0.20 read, $5 / $8 writes per MTok.
	usd, ok := llmprice.Cost("claude-opus-5-5", false, llmprice.Tokens{
		In: 1_000_000, Out: 1_000_000, CacheRead: 1_000_000, Cache5m: 1_000_000, Cache1h: 1_000_000,
	})
	assert.True(t, ok)
	assert.InDelta(t, 4+20+0.20+5+8, usd, eps)

	// One kind of token at a time: a sum would hide two swapped prices.
	for model, want := range map[string]llmprice.Rate{
		"claude-opus-5-6":   {In: 4, Out: 20, CacheRead: 0.20, Cache5m: 5, Cache1h: 8},
		"claude-sonnet-5-6": {In: 2, Out: 10, CacheRead: 0.10, Cache5m: 2.5, Cache1h: 4},
		"claude-opus-4-5":   {In: 5, Out: 25, CacheRead: 0.50, Cache5m: 6.25, Cache1h: 10},
		"claude-sonnet-4-5": {In: 3, Out: 15, CacheRead: 0.30, Cache5m: 3.75, Cache1h: 6},
	} {
		for _, c := range []struct {
			tokens llmprice.Tokens
			usd    float64
		}{
			{llmprice.Tokens{In: 1_000_000}, want.In},
			{llmprice.Tokens{Out: 1_000_000}, want.Out},
			{llmprice.Tokens{CacheRead: 1_000_000}, want.CacheRead},
			{llmprice.Tokens{Cache5m: 1_000_000}, want.Cache5m},
			{llmprice.Tokens{Cache1h: 1_000_000}, want.Cache1h},
		} {
			got, known := llmprice.Cost(model, false, c.tokens)
			assert.True(t, known, model)
			assert.InDelta(t, c.usd, got, eps, model)
		}
	}

	fast, _ := llmprice.Cost("claude-opus-5-5", true, llmprice.Tokens{Out: 1_000_000})
	assert.InDelta(t, 40, fast, eps, "fast mode is twice the price")
	for _, m := range []string{"claude-fable-5-2", "claude-mythos-5-2", "claude-opus-5-6", "claude-opus-5"} {
		_, ok = llmprice.Cost(m, true, llmprice.Tokens{Out: 1})
		assert.True(t, ok, m+" has a published fast price")
	}
	for _, m := range []string{"claude-haiku-5-5", "claude-sonnet-5-6", "claude-sonnet-5-5", "claude-fable-5-1", "claude-opus-4-8", "claude-opus-4-5", "claude-sonnet-4-5"} {
		_, ok = llmprice.Cost(m, true, llmprice.Tokens{Out: 1_000_000})
		assert.False(t, ok, m+" in fast mode has no published price: unknown, not invented")
	}

	// Haiku 5.5: the long card applies when the prompt is above 100K tokens.
	short, _ := llmprice.Cost("claude-haiku-5-5", false, llmprice.Tokens{In: 100_000, Out: 1_000_000})
	assert.InDelta(t, 0.01+0.50, short, eps)
	long, _ := llmprice.Cost("claude-haiku-5-5", false, llmprice.Tokens{In: 1000, CacheRead: 100_000, Out: 1_000_000})
	assert.InDelta(t, 0.0005+0.005+2.50, long, eps)

	dated, ok := llmprice.Cost("claude-haiku-4-5-20251001", false, llmprice.Tokens{Out: 1_000_000})
	assert.True(t, ok)
	assert.InDelta(t, 5, dated, eps)

	_, ok = llmprice.Cost("gpt-5", false, llmprice.Tokens{Out: 10})
	assert.False(t, ok, "an unknown model has no price, not a zero price")
	assert.False(t, llmprice.Known("<synthetic>"))
}
