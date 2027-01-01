package model

import (
	"math"
	"slices"
	"sort"
	"time"
)

// Views of the spend chart.
const (
	ViewDays  = "days" // the last 30 days, a bar each
	ViewDay   = "day"  // one of them by hour
	ViewHours = "48h"  // the last 48 hours
)

// ChartDays is how many days the chart goes back.
const ChartDays = 30

const chartHours = 48

// Bar is one day or hour of the chart.
type Bar struct {
	// At is its start and End the start of the next one, in the person's zone.
	At, End time.Time
	USD     float64
	Tokens  int64 // of work without a price
	// Later: it has not begun yet (the rest of today).
	Later bool
	// Tasks is what it is made of, the dearest first.
	Tasks []TaskBar
}

// Empty reports whether nothing was spent in the bar.
func (b *Bar) Empty() bool { return b.USD == 0 && b.Tokens == 0 }

// Chart is the spend of a project over one of the views.
type Chart struct {
	View   string
	Bars   []Bar
	USD    float64
	Tokens int64
	// Peak is the index of the dearest bar.
	Peak int
}

// NewChart lays out the empty bars of a view. day is the date that ViewDay
// shows, read as written: its time and zone do not count. The time zone is that
// of now.
func NewChart(view string, day, now time.Time) *Chart {
	c := &Chart{View: view}
	switch view {
	case ViewDay:
		for at, end := dayStart(day, 0, now.Location()), dayStart(day, 1, now.Location()); at.Before(end); at = at.Add(time.Hour) {
			c.Bars = append(c.Bars, Bar{At: at, End: at.Add(time.Hour)})
		}
	case ViewHours:
		// Not time.Date: when the clocks go back it takes the other of two equal hours.
		into := time.Duration(now.Minute())*time.Minute + time.Duration(now.Second())*time.Second + time.Duration(now.Nanosecond())
		at := now.Add(-into).Add(-(chartHours - 1) * time.Hour)
		for range chartHours {
			c.Bars = append(c.Bars, Bar{At: at, End: at.Add(time.Hour)})
			at = at.Add(time.Hour)
		}
	default:
		c.View = ViewDays
		for i := range ChartDays {
			back := i - ChartDays + 1
			c.Bars = append(c.Bars, Bar{At: dayStart(now, back, now.Location()), End: dayStart(now, back+1, now.Location())})
		}
	}
	for i := range c.Bars {
		c.Bars[i].Later = c.Bars[i].At.After(now)
	}
	return c
}

// dayStart is the first moment in loc of the date that is plus days after the
// date of day. It is not always 00:00: where the clocks change at midnight that
// hour is missing, or comes twice.
func dayStart(day time.Time, plus int, loc *time.Location) time.Time {
	date := dateOf(day).AddDate(0, 0, plus)
	at := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc).Add(-3 * time.Hour)
	for dateOf(at).Before(date) {
		at = at.Add(15 * time.Minute) // every zone and change is a multiple of it
	}
	return at
}

// dateOf is the date of t alone, as a day of UTC, where each has 24 hours.
func dateOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// ShownDay reports whether the date of day is one of the days of the chart.
func ShownDay(day, now time.Time) bool {
	date, today := dateOf(day), dateOf(now)
	return !date.Before(today.AddDate(0, 0, 1-ChartDays)) && !date.After(today)
}

// From and To bound what the chart shows; Unit is "day" or "hour".
func (c *Chart) From() time.Time { return c.Bars[0].At }

// To is the end of the last bar.
func (c *Chart) To() time.Time { return c.Bars[len(c.Bars)-1].End }

// Unit is what one bar covers, "day" or "hour".
func (c *Chart) Unit() string {
	if c.View == ViewDays {
		return "day"
	}
	return "hour"
}

// Fill puts the spend of the tasks into the bars.
func (c *Chart) Fill(parts []TaskBar) {
	for _, p := range parts {
		i := sort.Search(len(c.Bars), func(i int) bool { return c.Bars[i].At.After(p.At) }) - 1
		if i < 0 || (p.USD == 0 && p.UnpricedTokens == 0) {
			continue
		}
		b := &c.Bars[i]
		b.USD += p.USD
		b.Tokens += p.UnpricedTokens
		b.Tasks = append(b.Tasks, p)
		c.USD += p.USD
		c.Tokens += p.UnpricedTokens
	}
	for i := range c.Bars {
		slices.SortFunc(c.Bars[i].Tasks, func(a, b TaskBar) int {
			switch {
			case a.USD != b.USD:
				return cmpDesc(a.USD, b.USD)
			case a.UnpricedTokens != b.UnpricedTokens:
				return cmpDesc(float64(a.UnpricedTokens), float64(b.UnpricedTokens))
			}
			return slices.Compare(a.TaskID[:], b.TaskID[:])
		})
		if c.Bars[i].USD > c.Bars[c.Peak].USD {
			c.Peak = i
		}
	}
}

func cmpDesc(a, b float64) int {
	if a > b {
		return -1
	}
	return 1
}

// Empty reports whether the whole view has no spend.
func (c *Chart) Empty() bool { return c.USD == 0 && c.Tokens == 0 }

// Choose returns the index of the bar that starts at the unix time at, or the
// newest bar with spend when there is none (or the last one that has begun).
func (c *Chart) Choose(at int64) int {
	last, used := 0, -1
	for i := range c.Bars {
		b := &c.Bars[i]
		if at != 0 && b.At.Unix() == at {
			return i
		}
		if !b.Later {
			last = i
		}
		if !b.Empty() {
			used = i
		}
	}
	if used >= 0 {
		return used
	}
	return last
}

// Busy counts the bars with spend.
func (c *Chart) Busy() int {
	n := 0
	for i := range c.Bars {
		if !c.Bars[i].Empty() {
			n++
		}
	}
	return n
}

// Scale is the distance between two lines of the axis and the value at its
// top: 1, 2 or 5 times a power of ten, at most four lines above zero.
func (c *Chart) Scale() (step, top float64) {
	peak := c.Bars[c.Peak].USD
	if peak <= 0 {
		return 1, 1
	}
	unit := math.Pow(10, math.Floor(math.Log10(peak/4)))
	step = 10 * unit
	for _, f := range []float64{1, 2, 5} {
		if peak <= 4*f*unit {
			step = f * unit
			break
		}
	}
	return step, math.Ceil(peak/step-1e-9) * step
}
