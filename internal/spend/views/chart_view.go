package views

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"time"

	"github.com/a-h/templ"

	"iamhero.dev/internal/spend/model"
)

// ChartView is the "Spend" card of the project page: the chart and the tasks
// of its chosen bar.
type ChartView struct {
	ProjectID string
	Chart     *model.Chart
	// Chosen is the index of the bar whose tasks are listed; Picked says the
	// person chose it, so a refresh keeps it instead of going to the newest.
	Chosen int
	Picked bool
	// Tasks are the tasks of the chosen bar, the dearest first.
	Tasks []ChartTask

	step, top float64
}

// ChartTask is one task of the chosen bar. Key is "" for a task that is gone.
type ChartTask struct {
	Key, Title string
	USD        float64
	Tokens     int64
}

// NewChartView prepares the card.
func NewChartView(projectID string, c *model.Chart, chosen int, picked bool, tasks []ChartTask) *ChartView {
	v := &ChartView{ProjectID: projectID, Chart: c, Chosen: chosen, Picked: picked, Tasks: tasks}
	v.step, v.top = c.Scale()
	return v
}

func (v *ChartView) address(view string, day time.Time, at int64) string {
	q := url.Values{"view": {view}}
	if view == model.ViewDay {
		q.Set("day", day.Format(time.DateOnly))
	}
	if at != 0 {
		q.Set("at", strconv.FormatInt(at, 10))
	}
	return "/projects/" + v.ProjectID + "/spend-chart?" + q.Encode()
}

// URL is the card's own address: a refresh keeps the view and the chosen bar.
func (v *ChartView) URL() string {
	if v.Picked {
		return v.barURL(v.Chosen)
	}
	return v.address(v.Chart.View, v.Chart.From(), 0)
}

func (v *ChartView) viewURL(view string) string { return v.address(view, time.Time{}, 0) }

func (v *ChartView) barURL(i int) string {
	return v.address(v.Chart.View, v.Chart.From(), v.Chart.Bars[i].At.Unix())
}

// hoursURL opens the chosen day by hour.
func (v *ChartView) hoursURL() string { return v.address(model.ViewDay, v.bar().At, 0) }

func (v *ChartView) bar() *model.Bar { return &v.Chart.Bars[v.Chosen] }

func (v *ChartView) days() bool { return v.Chart.View == model.ViewDays }

func (v *ChartView) title() string {
	if v.Chart.View == model.ViewDay {
		return "Spend · " + v.Chart.From().Format("Mon 2 Jan")
	}
	return "Spend"
}

// name says which day or hour a bar is.
func (v *ChartView) name(b *model.Bar) string {
	hours := hourName(b.At)
	switch v.Chart.View {
	case model.ViewDays:
		return b.At.Format("Mon 2 Jan")
	case model.ViewDay:
		return hours
	}
	return b.At.Format("Mon 2 Jan") + ", " + hours
}

// hourName is an hour by the clock on the wall. When the clocks go back one
// hour comes twice, so both of them also say their zone.
func hourName(at time.Time) string {
	end := time.Date(2000, 1, 1, at.Hour()+1, at.Minute(), 0, 0, time.UTC)
	s := at.Format("15:04") + "–" + end.Format("15:04")
	if at.Add(time.Hour).Hour() == at.Hour() || at.Add(-time.Hour).Hour() == at.Hour() {
		s += " " + at.Format("MST")
	}
	return s
}

// label is a bar in words, for the tooltip and a screen reader.
func (v *ChartView) label(b *model.Bar) string {
	s := v.name(b) + ": " + v.amount(b.USD, b.Tokens)
	if b.USD > 0 && b.Tokens > 0 {
		s += " and " + Tokens(b.Tokens) + " tokens without a price"
	}
	return s
}

// amount is a sum of dollars; work that has only tokens reads "no price".
func (v *ChartView) amount(usd float64, toks int64) string {
	if usd == 0 && toks > 0 {
		return Tokens(toks) + " tokens, no price"
	}
	return Money(usd)
}

// height is a bar's height; the smallest spend is still seen (.t-spend-bar i).
func (v *ChartView) height(usd float64) string { return percent(usd / v.top) }

func percent(part float64) string {
	return "height:" + strconv.FormatFloat(part*100, 'f', 2, 64) + "%"
}

func bottom(part float64) string {
	return "bottom:" + strconv.FormatFloat(part*100, 'f', 2, 64) + "%"
}

// tipPlace keeps the tooltip of bar i of n inside the plot, whatever its text:
// the point of the tooltip that stands on the bar moves from its left edge to
// its right edge as the bar does, and it is never wider than the n bars.
func tipPlace(i, n int) templ.SafeCSS {
	at := 50.0
	if n > 1 {
		at = 100 * float64(i) / float64(n-1)
	}
	return templ.SafeCSS(fmt.Sprintf("left:%.2f%%;transform:translateX(-%.2f%%);max-width:%d%%", at, at, 100*n))
}

// gridLine is one line of the dollar axis.
type gridLine struct {
	Label string
	Part  float64
}

func (v *ChartView) lines() []gridLine {
	n := int(math.Round(v.top / v.step))
	decimals := max(0, int(math.Ceil(-math.Log10(v.step)-1e-9)))
	out := make([]gridLine, 0, n+1)
	for i := range n + 1 {
		label := "$0"
		if i > 0 {
			label = "$" + strconv.FormatFloat(float64(i)*v.step, 'f', decimals, 64)
		}
		out = append(out, gridLine{Label: label, Part: float64(i) / float64(n)})
	}
	return out
}

// tick is the label under a bar: Mondays of the days, every sixth hour, and
// the date where a day of the last 48 hours begins. Short is what a phone
// shows, "" for nothing.
func (v *ChartView) tick(b *model.Bar) (full, short string, strong bool) {
	hour := b.At.Format("15:04")
	newDay := b.At.Add(-time.Hour).Day() != b.At.Day() // 01:00 where midnight is missing
	switch {
	case v.days():
		if b.At.Weekday() == time.Monday {
			return b.At.Format("2 Jan"), b.At.Format("2 Jan"), false
		}
	case b.At.Hour()%6 != 0 && !newDay:
	case v.Chart.View == model.ViewDay:
		return hour, hour, false
	case newDay:
		return b.At.Format("Mon 2 Jan"), b.At.Format("Mon"), true
	case b.At.Hour() == 12:
		return hour, hour, false
	default:
		return hour, "", false
	}
	return "", "", false
}

// stat is one number of the strip above the chart.
type stat struct{ Name, Value, Note string }

func (v *ChartView) stats() []stat {
	c := v.Chart
	noPriceTokens := stat{"no price", Tokens(c.Tokens), "tokens"}
	if v.days() {
		return []stat{
			{"30 days", Money(c.USD), ""},
			{"today", Money(c.Bars[len(c.Bars)-1].USD), ""},
			{"a day, on average", Money(c.USD / model.ChartDays), ""},
			noPriceTokens,
		}
	}
	name := "48 hours"
	if c.View == model.ViewDay {
		name = "this day"
	}
	return []stat{
		{name, Money(c.USD), ""},
		{"most in an hour", Money(c.Bars[c.Peak].USD), ""},
		{"hours with work", strconv.Itoa(c.Busy()), ""},
		noPriceTokens,
	}
}

// triggers: the waiter says when it summed new spend of this project.
func (v *ChartView) triggers() string {
	return "fresh-refresh, spend-changed-" + v.ProjectID + " from:body, spend-changed from:body, poll-offline-5m from:body"
}

// tabIndex makes the chosen bar the one stop of the chart for Tab.
func (v *ChartView) tabIndex(i int) string {
	if i == v.Chosen {
		return "0"
	}
	return "-1"
}
