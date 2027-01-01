package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokensOf(t *testing.T) {
	last := time.Date(2026, 12, 20, 1, 30, 0, 0, time.UTC)
	entry := func(ago time.Duration, model string) UsageEntry {
		return UsageEntry{At: last.Add(-ago), Model: model, Tokens: Tokens{In: 10, Out: 1000, CacheRead: 90, Cache1h: 5}}
	}
	tr := &Transcript{LastAt: last, UsageKnown: true, Usage: []UsageEntry{
		entry(72*time.Hour, "claude-opus-5-6"), entry(2*time.Hour, "claude-opus-5-6"), entry(time.Minute, "claude-opus-5-6"),
		entry(time.Minute, "claude-opus-5-6"), entry(0, "no-price"),
	}}
	got := TokensOf(tr)
	require.Len(t, got.Models, 2)
	assert.EqualValues(t, 5*1105, got.Total())
	require.Len(t, got.Hours, 2, "one row an hour, nothing older than two days, nothing without a price")
	one, _ := priceOf(&tr.Usage[0])
	assert.InDelta(t, 2*one, got.Since(last.Truncate(24*time.Hour)), 1e-9, "yesterday is not today")
	assert.InDelta(t, 3*one, got.Since(last.Add(-24*time.Hour)), 1e-9)
	assert.False(t, got.Partial)

	from := last
	tr.UsageFrom = &from
	assert.True(t, TokensOf(tr).Partial)
	assert.Nil(t, TokensOf(&Transcript{}), "an old hook sends no usage")
	assert.Zero(t, (*SessionTokens)(nil).Total())
	assert.Zero(t, (*SessionTokens)(nil).Since(last))
}
