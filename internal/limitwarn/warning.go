// Package limitwarn tells the owner when a Claude profile's weekly limit is
// forecast to run out before it resets: a warning line on Settings -> Runners
// and in Today, and one push per profile per weekly window.
//
// The forecast itself is claudelimits/forecast; this package feeds it the
// stored samples and decides what to show and when to push. Every text it
// produces says "estimate": the forecast is a straight-line guess from the
// use so far, not a promise.
package limitwarn

import (
	"fmt"
	"time"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/claudelimits/forecast"
)

// Warning is a profile whose weekly use is forecast to reach the limit before
// the window resets.
type Warning struct {
	RunnerID  string
	Runner    string // the runner's name, for the Today line
	Profile   string
	RunsOutAt time.Time
	ResetsAt  time.Time
	Projected float64 // use at the reset, percent (above 100)
}

// Assess forecasts one profile from its stored samples and returns a warning,
// or nil when there is no forecast (not enough data, no fresh sample, the
// window is about to end) or the limit lasts. Samples without a weekly number
// or a reset time carry nothing for the weekly window and are skipped; a
// failed read is a reason, not a sample of use.
func Assess(samples []claudelimits.Sample, now time.Time) *Warning {
	in := make([]forecast.Sample, 0, len(samples))
	for i := range samples {
		w := samples[i].Weekly
		if !w.Known() || w.ResetsAt == nil {
			continue
		}
		in = append(in, forecast.Sample{At: w.At, Used: *w.Used, Reset: *w.ResetsAt})
	}
	r := forecast.Compute(in, now)
	if !r.Warn() || r.RunsOut == nil {
		return nil
	}
	return &Warning{RunsOutAt: *r.RunsOut, ResetsAt: r.Reset, Projected: r.Projected}
}

// Text is the warning as one line, worded as an estimate:
// "work weekly limit may run out Thu ~15:00 UTC (estimate), resets Sat 09:00 UTC".
// The profile name came from the machine: whoever renders the line escapes it.
func (w *Warning) Text() string {
	return fmt.Sprintf("%s weekly limit may run out %s ~%s UTC (estimate), resets %s UTC",
		w.Profile, w.RunsOutAt.UTC().Format("Mon"), w.RunsOutAt.UTC().Add(30*time.Minute).Truncate(time.Hour).Format("15:04"),
		w.ResetsAt.UTC().Format("Mon 15:04"))
}

// TextOn is Text with the runner first, for places that do not sit under the
// runner's own row (Today, the push): two computers may each have a "default".
func (w *Warning) TextOn() string { return w.Runner + ": " + w.Text() }
