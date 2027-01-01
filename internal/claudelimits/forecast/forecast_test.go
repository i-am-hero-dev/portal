package forecast_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/claudelimits/forecast"
)

// base is a fixed "now": tests never read the clock.
var base = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func hours(h float64) time.Duration { return time.Duration(h * float64(time.Hour)) }

// series makes one sample per hour from `from` to `to` (inclusive), the use
// given by f(hours since from), all belonging to the window that ends at reset.
func series(from, to, reset time.Time, f func(h float64) float64) []forecast.Sample {
	var out []forecast.Sample
	for t := from; !t.After(to); t = t.Add(time.Hour) {
		out = append(out, forecast.Sample{At: t, Used: f(t.Sub(from).Hours()), Reset: reset})
	}
	return out
}

func near(t *testing.T, want, got, tol float64, msg string) {
	t.Helper()
	assert.InDelta(t, want, got, tol, msg)
}

// S1: 60% used in the first 3 of 7 days at a steady rate: about 140% at the
// reset, running out on day 5, and the warning fires.
func TestCompute_S1_AWeekThatWillNotLast(t *testing.T) {
	reset := base.Add(4 * 24 * time.Hour) // the window started 3 days ago
	start := reset.Add(-forecast.Window)
	s := series(start, base, reset, func(h float64) float64 { return 20.0 / 24 * h })

	r := forecast.Compute(s, base)
	require.True(t, r.Enough, r.Reason)
	near(t, 60, r.Used, 0.01, "u_now")
	near(t, 140, r.Projected, 0.5, "projected at the reset")
	require.NotNil(t, r.RunsOut)
	near(t, 48, r.RunsOut.Sub(base).Hours(), 0.1, "runs out 48h from now = day 5 of the window")
	assert.True(t, r.RunsOut.Before(reset))
	assert.True(t, r.Warn())
	assert.True(t, r.HasDay)
	assert.False(t, r.DayInterpolated)
}

// A week that lasts: projected under 100%, no run-out time, no warning.
func TestCompute_AWeekThatLasts_NoWarning(t *testing.T) {
	reset := base.Add(4 * 24 * time.Hour)
	start := reset.Add(-forecast.Window)
	s := series(start, base, reset, func(h float64) float64 { return 10.0 / 24 * h })
	r := forecast.Compute(s, base)
	require.True(t, r.Enough)
	near(t, 70, r.Projected, 0.5, "projected")
	assert.Nil(t, r.RunsOut)
	assert.False(t, r.Warn())
}

// Use that is not growing has no run-out time and projects the current use.
func TestCompute_NoGrowth(t *testing.T) {
	reset := base.Add(4 * 24 * time.Hour)
	s := series(reset.Add(-forecast.Window), base, reset, func(float64) float64 { return 0 })
	r := forecast.Compute(s, base)
	require.True(t, r.Enough)
	assert.Zero(t, r.Rate)
	assert.Zero(t, r.Projected)
	assert.Nil(t, r.RunsOut)
}

// S2: too little data gives no forecast and no warning.
func TestCompute_S2_TooLittleData(t *testing.T) {
	reset := func(ageHours float64) time.Time { return base.Add(-hours(ageHours)).Add(forecast.Window) }
	grow := func(float64) float64 { return 90 }
	cases := []struct {
		name    string
		samples []forecast.Sample
		want    forecast.Reason
	}{
		{"window under 6 hours old", series(base.Add(-hours(5)), base, reset(5), grow), forecast.ReasonWindowYoung},
		{"exactly 5h59m old is still too young", series(base.Add(-hours(5.98)), base, reset(5.98), grow), forecast.ReasonWindowYoung},
		{
			"samples cover under half of the hours",
			// 30 hours old; samples only in the last 5 hours: 5 of 30 hours covered
			series(base.Add(-hours(4)), base, reset(30), grow), forecast.ReasonLowCoverage,
		},
		{"no sample in the last hour (stale)", series(base.Add(-hours(40)), base.Add(-hours(2)), reset(40), grow), forecast.ReasonNoFreshData},
		{"no samples at all", nil, forecast.ReasonNoFreshData},
		{"the newest sample's window already ended", series(base.Add(-hours(3)), base, base.Add(-time.Minute), grow), forecast.ReasonResetPassed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := forecast.Compute(tc.samples, base)
			assert.False(t, r.Enough)
			assert.Equal(t, tc.want, r.Reason)
			assert.False(t, r.Warn(), "no forecast means no warning")
			assert.Nil(t, r.RunsOut)
		})
	}
}

// The edges of the rules: exactly 6 hours old with every hour sampled is
// enough; exactly half the hours covered is enough, one hour fewer is not;
// a sample exactly an hour old is still fresh, a minute older is stale.
func TestCompute_Boundaries(t *testing.T) {
	grow := func(h float64) float64 { return h }
	reset := base.Add(-hours(6)).Add(forecast.Window)
	assert.True(t, forecast.Compute(series(base.Add(-hours(6)), base, reset, grow), base).Enough, "6h old")

	// 30 hours old, every other hour sampled: 15 of 30 hours = 50%.
	reset30 := base.Add(-hours(30)).Add(forecast.Window)
	var half []forecast.Sample
	for h := 0; h < 30; h += 2 {
		half = append(half, forecast.Sample{At: base.Add(-hours(30)).Add(hours(float64(h)) + 10*time.Minute), Used: float64(h), Reset: reset30})
	}
	half = append(half, forecast.Sample{At: base, Used: 30, Reset: reset30}) // now: the 30th hour bucket is not elapsed yet
	assert.True(t, forecast.Compute(half, base).Enough, "15/30 hours covered")
	assert.Equal(t, forecast.ReasonLowCoverage, forecast.Compute(half[2:], base).Reason, "13/30 covered")

	stale := []forecast.Sample{{At: base.Add(-time.Hour), Used: 10, Reset: reset30}}
	assert.NotEqual(t, forecast.ReasonNoFreshData, forecast.Compute(stale, base).Reason, "1h old is fresh")
	stale[0].At = base.Add(-time.Hour - time.Minute)
	assert.Equal(t, forecast.ReasonNoFreshData, forecast.Compute(stale, base).Reason, "61 min old is stale")
}

// S4: steady 5%/day, 10 hours offline, then 20% in 2 hours. The gap is not
// zero use, and the 24-hour rate reflects the burst.
func TestCompute_S4_BurstAfterAnOfflineGap(t *testing.T) {
	reset := base.Add(2 * 24 * time.Hour) // window age: 5 days
	start := reset.Add(-forecast.Window)
	steady := func(h float64) float64 { return 5.0 / 24 * h }

	gapStart := base.Add(-12 * time.Hour)
	s := series(start, gapStart, reset, steady)
	// Offline for 10 hours: the counter kept running, but nothing was sampled.
	burstFrom := gapStart.Add(10 * time.Hour)
	uBefore := steady(burstFrom.Sub(start).Hours())
	s = append(s,
		forecast.Sample{At: burstFrom, Used: uBefore, Reset: reset},
		forecast.Sample{At: burstFrom.Add(time.Hour), Used: uBefore + 10, Reset: reset},
		forecast.Sample{At: base, Used: uBefore + 20, Reset: reset},
	)

	r := forecast.Compute(s, base)
	require.True(t, r.Enough, r.Reason)
	require.True(t, r.HasDay)
	u24 := steady(base.Add(-24 * time.Hour).Sub(start).Hours())
	near(t, (r.Used-u24)/24, r.RateDay, 1e-9, "r_24 is the counter's difference over 24h, so the gap is not zero use")
	assert.Greater(t, r.RateDay, 5.0/24+0.8, "r_24 reflects the 20% burst, not just the steady 5%/day")
	near(t, r.Used/120, r.RateWeek, 1e-9, "r_week")
	near(t, 0.5*r.RateDay+0.5*r.RateWeek, r.Rate, 1e-9, "rate is the plain average of the two")
	assert.Greater(t, r.Rate, r.RateWeek, "the burst raised the rate above the week's average")
}

// Hours with no sample lower the coverage: a long outage can make a forecast
// refuse, it never counts as zero use.
func TestCompute_LongOutageLowersCoverage(t *testing.T) {
	reset := base.Add(4 * 24 * time.Hour)
	start := reset.Add(-forecast.Window)
	s := series(start, start.Add(10*time.Hour), reset, func(h float64) float64 { return h })
	s = append(s, forecast.Sample{At: base, Used: 50, Reset: reset}) // 11 of 72 hours covered
	r := forecast.Compute(s, base)
	assert.False(t, r.Enough)
	assert.Equal(t, forecast.ReasonLowCoverage, r.Reason)
}

// With no sample near 24 hours ago, the reading is estimated along a straight
// line between the samples on each side of the gap, and says so.
func TestCompute_DayReadingInterpolatedAcrossAGap(t *testing.T) {
	reset := base.Add(2 * 24 * time.Hour)
	start := reset.Add(-forecast.Window)
	line := func(h float64) float64 { return 0.5 * h } // 0.5%/h
	s := series(start, base.Add(-30*time.Hour), reset, line)
	s = append(s, series(base.Add(-18*time.Hour), base, reset, func(h float64) float64 {
		return line(base.Add(-18*time.Hour).Sub(start).Hours() + h)
	})...)
	r := forecast.Compute(s, base)
	require.True(t, r.Enough, r.Reason)
	require.True(t, r.HasDay)
	assert.True(t, r.DayInterpolated)
	near(t, 0.5, r.RateDay, 1e-9, "a straight line gives back its own slope")
}

// S5: the weekly reset happened 5 hours ago. Samples from before it never
// count: the result is "not enough data", and once the window is old enough
// only post-reset samples shape the forecast.
func TestCompute_S5_ResetInsideTheDayWindow(t *testing.T) {
	oldReset := base.Add(-5 * time.Hour)
	newReset := oldReset.Add(forecast.Window)
	before := series(oldReset.Add(-30*time.Hour), oldReset.Add(-time.Minute), oldReset, func(h float64) float64 { return 70 + h/3 })
	after := series(oldReset.Add(time.Minute), base, newReset, func(h float64) float64 { return h / 10 })

	r := forecast.Compute(append(append([]forecast.Sample{}, before...), after...), base)
	assert.False(t, r.Enough)
	assert.Equal(t, forecast.ReasonWindowYoung, r.Reason)
	assert.False(t, r.Warn())

	// Two hours later the window is 7 hours old: enough, and the 90%-ish
	// readings from before the reset play no part.
	later := base.Add(2 * time.Hour)
	more := series(base.Add(time.Hour), later, newReset, func(h float64) float64 { return 0.5 + h/10 + 0.1 })
	r = forecast.Compute(append(append(append([]forecast.Sample{}, before...), after...), more...), later)
	require.True(t, r.Enough, r.Reason)
	assert.Less(t, r.Used, 2.0, "u_now is the new window's")
	assert.False(t, r.HasDay, "the window is under 24 hours old: no r_24, and no reading from before the reset")
	assert.Less(t, r.Projected, 100.0)
	assert.False(t, r.Warn())
}

// Unreadable samples are ignored, order does not matter, and a sample from the
// future (a clock that ran ahead) is not "now".
func TestCompute_IgnoresUnreadableAndUnordered(t *testing.T) {
	reset := base.Add(4 * 24 * time.Hour)
	start := reset.Add(-forecast.Window)
	good := series(start, base, reset, func(h float64) float64 { return 20.0 / 24 * h })
	want := forecast.Compute(good, base)

	noisy := append([]forecast.Sample{}, good...)
	noisy = append(noisy,
		forecast.Sample{At: base, Used: math.NaN(), Reset: reset},
		forecast.Sample{At: base, Used: -5, Reset: reset},
		forecast.Sample{At: base, Used: 140, Reset: reset},
		forecast.Sample{At: base.Add(time.Minute), Used: 99, Reset: reset}, // from the future
	)
	// reverse the order
	for i, j := 0, len(noisy)-1; i < j; i, j = i+1, j-1 {
		noisy[i], noisy[j] = noisy[j], noisy[i]
	}
	got := forecast.Compute(noisy, base)
	assert.Equal(t, want, got)
}
