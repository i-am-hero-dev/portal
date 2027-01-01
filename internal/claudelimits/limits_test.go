package claudelimits_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/claudelimits"
)

var now = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func f(v float64) *float64 { return &v }

func TestClean_RepairsRunnerValues(t *testing.T) {
	soon := now.Add(24 * time.Hour)
	far := now.Add(30 * 24 * time.Hour)
	tests := []struct {
		name string
		in   *claudelimits.Limits
		want func(t *testing.T, l *claudelimits.Limits)
	}{
		{"nil stays nil", nil, func(t *testing.T, l *claudelimits.Limits) { require.Nil(t, l) }},
		{"numbers outside 0..100 are unknown, with a reason", &claudelimits.Limits{
			Weekly: claudelimits.Window{Used: f(140), At: now}, FiveHour: claudelimits.Window{Used: f(math.NaN()), At: now},
		}, func(t *testing.T, l *claudelimits.Limits) {
			require.False(t, l.Weekly.Known())
			require.False(t, l.FiveHour.Known())
			require.Equal(t, claudelimits.ReasonUnavailable, l.Reason)
		}},
		{"a good number keeps its reset and drops a free-text reason", &claudelimits.Limits{
			Weekly: claudelimits.Window{Used: f(40), At: now, ResetsAt: &soon}, Reason: "<script>",
		}, func(t *testing.T, l *claudelimits.Limits) {
			require.InDelta(t, 40, *l.Weekly.Used, 0.001)
			require.Equal(t, soon, *l.Weekly.ResetsAt)
			require.Empty(t, l.Reason)
		}},
		{"a reset far away is dropped, a future time of measure is the hub's now", &claudelimits.Limits{
			Weekly: claudelimits.Window{Used: f(1), At: now.Add(48 * time.Hour), ResetsAt: &far},
		}, func(t *testing.T, l *claudelimits.Limits) {
			require.Nil(t, l.Weekly.ResetsAt)
			require.Equal(t, now, l.Weekly.At)
		}},
		{"nothing known and no reason is still not 0%", &claudelimits.Limits{}, func(t *testing.T, l *claudelimits.Limits) {
			require.Equal(t, claudelimits.ReasonUnavailable, l.Reason)
			require.False(t, l.Weekly.Known())
		}},
		{"an unknown reason word becomes source_unavailable", &claudelimits.Limits{Reason: "<img src=x onerror=alert(1)>"}, func(t *testing.T, l *claudelimits.Limits) {
			require.Equal(t, claudelimits.ReasonUnavailable, l.Reason)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.want(t, tt.in.Clean(now)) })
	}
}

func TestStaleAt(t *testing.T) {
	require.False(t, claudelimits.StaleAt(now.Add(-59*time.Minute), now))
	require.True(t, claudelimits.StaleAt(now.Add(-3*time.Hour), now))
	require.True(t, claudelimits.StaleAt(time.Time{}, now))
}
