package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWeekStart(t *testing.T) {
	monday := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	for name, at := range map[string]time.Time{
		"monday midnight":   monday,
		"new year":          time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		"last second":       time.Date(2027, 1, 3, 23, 59, 59, 0, time.UTC),
		"another time zone": time.Date(2027, 1, 4, 1, 0, 0, 0, time.FixedZone("east", 2*3600)),
	} {
		require.Equal(t, monday, WeekStart(at), name)
	}
	require.Equal(t, monday.AddDate(0, 0, -7), WeekStart(monday.Add(-time.Second)))
}

func TestFillWeeks(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	require.Nil(t, FillWeeks(nil, now), "nothing to show")

	old := WeekCount{Week: FirstCountedWeek(now), Sessions: 2, Failed: 1}
	got := FillWeeks([]WeekCount{old}, now)
	require.Len(t, got, WeekCountWeeks)
	require.Equal(t, WeekCount{Week: WeekStart(now)}, got[0], "this week comes first, with zeros")
	require.Equal(t, old, got[WeekCountWeeks-1])
}
