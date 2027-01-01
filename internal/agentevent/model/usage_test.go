package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

func TestCleanUsage(t *testing.T) {
	got, cut := model.CleanUsage([]model.UsageInput{
		{At: "2026-11-26T12:00:05Z", Model: "b", Out: 5},
		{At: "2026-11-26T12:00:01Z", Model: "a", Out: -3, In: 1 << 40},
		{At: "not a time", Model: "c"},
		{At: "2026-11-26T12:00:02Z", Model: ""},
	})
	require.Len(t, got, 2, "no time or no model: dropped")
	assert.Zero(t, cut, "nothing cut by the cap")
	assert.Equal(t, "a", got[0].Model, "ordered by time")
	assert.Zero(t, got[0].Out, "negative counts become 0")
	assert.EqualValues(t, int64(1)<<32, got[0].In, "huge counts are bounded")
}

func TestCleanUsage_KeepsTheNewest(t *testing.T) {
	in := make([]model.UsageInput, model.MaxUsage+5)
	for i := range in {
		in[i] = model.UsageInput{At: now.Add(timeSeconds(i)).Format("2006-01-02T15:04:05Z07:00"), Model: "m", Out: int64(i)}
	}
	got, cut := model.CleanUsage(in)
	require.Len(t, got, model.MaxUsage)
	assert.Equal(t, 5, cut)
	assert.EqualValues(t, 5, got[0].Out)
}

func TestNewTranscript_UsageKnownOnlyWhenSent(t *testing.T) {
	tr, err := model.NewTranscript(in(model.TurnInput{At: "2026-11-26T12:00:00Z", Role: "user", Text: "hi"}), "mac", now)
	require.NoError(t, err)
	assert.False(t, tr.UsageKnown)

	withUsage := in(model.TurnInput{At: "2026-11-26T12:00:00Z", Role: "user", Text: "hi"})
	withUsage.Usage = &[]model.UsageInput{{At: "2026-11-26T12:00:01Z", Model: "m", Out: 7}}
	tr, err = model.NewTranscript(withUsage, "mac", now)
	require.NoError(t, err)
	assert.True(t, tr.UsageKnown)
	require.Len(t, tr.Usage, 1)
	assert.EqualValues(t, 7, tr.Usage[0].Out)
}

func timeSeconds(i int) time.Duration { return time.Duration(i) * time.Second }
