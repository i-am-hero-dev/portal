package limitwarn

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/claudelimits"
)

var t0 = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC) // window start; the reset is a week later

func sample(at time.Time, used float64, reset time.Time) claudelimits.Sample {
	u := used
	return claudelimits.Sample{Weekly: claudelimits.Window{Used: &u, At: at, ResetsAt: &reset}}
}

// 60% used in the first 3 of 7 days: the warning exists, is projected near
// 140% and runs out on day 5, and the line says estimate.
func TestAssess_WeekThatWillNotLast(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	var ss []claudelimits.Sample
	for h := 0; h <= 72; h++ {
		ss = append(ss, sample(t0.Add(time.Duration(h)*time.Hour), float64(h)*60/72, reset))
	}
	w := Assess(ss, t0.Add(72*time.Hour))
	require.NotNil(t, w)
	require.InDelta(t, 140, w.Projected, 2)
	require.InDelta(t, 120, w.RunsOutAt.Sub(t0).Hours(), 6, "run-out five days into the window")
	w.Profile, w.Runner = "work", "mac"
	require.Equal(t, "work weekly limit may run out Sat ~09:00 UTC (estimate), resets Mon 09:00 UTC", w.Text())
	require.Equal(t, "mac: "+w.Text(), w.TextOn())
}

func TestAssess_NoWarning(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	tests := []struct {
		name string
		ss   []claudelimits.Sample
		now  time.Time
	}{
		{"nothing stored", nil, t0.Add(48 * time.Hour)},
		{"the limit lasts", []claudelimits.Sample{sample(t0.Add(12*time.Hour), 2, reset), sample(t0.Add(24*time.Hour), 4, reset), sample(t0.Add(36*time.Hour), 6, reset), sample(t0.Add(48*time.Hour), 8, reset)}, t0.Add(48 * time.Hour)},
		{"a failed read carries no use", []claudelimits.Sample{{Reason: claudelimits.ReasonNotSignedIn}}, t0.Add(48 * time.Hour)},
		{"only 2 hours into the window", []claudelimits.Sample{sample(t0.Add(time.Hour), 30, reset), sample(t0.Add(2*time.Hour), 60, reset)}, t0.Add(2 * time.Hour)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { require.Nil(t, Assess(tt.ss, tt.now)) })
	}
}

// One push per profile per window; again only when the run-out moves earlier
// by 12 hours or more: 11 hours stays quiet, 13 hours pushes.
func TestShouldPush_ResendThresholdBothSides(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	out := t0.Add(5 * 24 * time.Hour)
	prev := &PushState{ResetsAt: reset, RunsOutAt: out}
	w := func(runsOut, rst time.Time) *Warning { return &Warning{RunsOutAt: runsOut, ResetsAt: rst} }

	require.True(t, ShouldPush(nil, w(out, reset)), "never pushed")
	require.False(t, ShouldPush(prev, w(out, reset)), "the same estimate")
	require.False(t, ShouldPush(prev, w(out.Add(-11*time.Hour), reset)), "11 hours earlier")
	require.True(t, ShouldPush(prev, w(out.Add(-13*time.Hour), reset)), "13 hours earlier")
	require.True(t, ShouldPush(prev, w(out.Add(-12*time.Hour), reset)), "exactly 12 hours is enough")
	require.False(t, ShouldPush(prev, w(out.Add(10*time.Hour), reset)), "later is quiet")
	require.False(t, ShouldPush(prev, w(out, reset.Add(20*time.Minute))), "a reset that moved by minutes is the same window")
	require.True(t, ShouldPush(prev, w(out.Add(7*24*time.Hour), reset.Add(7*24*time.Hour))), "next window pushes again")
}
