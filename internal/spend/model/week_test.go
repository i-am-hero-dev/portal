package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSumWeek(t *testing.T) {
	start := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	tasks := make([]DoneTask, 6)
	for i := range tasks {
		tasks[i].ID = bson.NewObjectID()
	}
	w := SumWeek(start, tasks, map[bson.ObjectID]Total{ // nothing ran on tasks 4 and 5
		tasks[0].ID: {USD: 10}, tasks[1].ID: {USD: 1}, tasks[2].ID: {USD: 4}, tasks[3].ID: {USD: 3, Partial: true},
	})
	assert.Equal(t, 6, w.Done)
	assert.Equal(t, 3, w.Priced)
	assert.InDelta(t, 18, w.USD, 1e-9, "the known part of an unknown task is in the sum")
	assert.InDelta(t, 4, w.MedianUSD, 1e-9, "and not in the median")
	require.Len(t, w.Unknown, 1)
	assert.Equal(t, tasks[3].ID, w.Unknown[0].ID)
	assert.InDelta(t, 3, w.Unknown[0].KnownUSD, 1e-9)
	assert.Equal(t, 2, w.Untracked, "not a zero in the median")
}

func TestMedian(t *testing.T) {
	assert.Zero(t, median(nil))
	assert.InDelta(t, 2, median([]float64{2}), 1e-9)
	assert.InDelta(t, 3, median([]float64{4, 2}), 1e-9)
}

func TestShownWeek(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC) // a Wednesday
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		require.NoError(t, err)
		return d
	}
	assert.True(t, ShownWeek(day("2026-12-21"), now))
	assert.True(t, ShownWeek(day("2026-11-02"), now), "the eighth week")
	assert.False(t, ShownWeek(day("2026-10-26"), now), "too old")
	assert.False(t, ShownWeek(day("2026-12-28"), now), "not begun")
	assert.False(t, ShownWeek(day("2026-12-22"), now), "a Tuesday")
}
