package views

import (
	"fmt"
	"time"

	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/spend/model"
)

// ProjectView is the "spend per task" card: its weeks, newest first, without
// their prices.
type ProjectView struct {
	ProjectID string
	Weeks     []*WeekView
}

// NewProjectView counts the done tasks of each shown week. Weeks before the
// project's first done task are left out; the current one is always there.
// Without a done task in any week there is nothing to show (no weeks).
func NewProjectView(projectID string, done []model.DoneTask, now time.Time) *ProjectView {
	v := &ProjectView{ProjectID: projectID}
	counts := map[time.Time]int{}
	for i := range done {
		counts[runnermodel.WeekStart(done[i].DoneAt)]++
	}
	shown := 0
	for i := range model.Weeks {
		start := runnermodel.WeekStart(now).AddDate(0, 0, -7*i)
		w := &WeekView{ProjectID: projectID, Now: now, Week: &model.Week{Start: start, Done: counts[start]}}
		if w.Week.Done > 0 {
			w.Loading = true // nothing done, nothing to price
			shown = i + 1
		}
		v.Weeks = append(v.Weeks, w)
	}
	v.Weeks = v.Weeks[:shown]
	return v
}

// URL is the card's own address (refresh).
func (v *ProjectView) URL() string { return "/projects/" + v.ProjectID + "/spend" }

// WeekView is one week of the card.
type WeekView struct {
	ProjectID string
	Now       time.Time
	// Loading: only Done is known, the row asks for its prices.
	Loading bool
	Week    *model.Week
}

func (v *WeekView) day() string { return v.Week.Start.Format(time.DateOnly) }

// URL is the week's own address.
func (v *WeekView) URL() string { return "/projects/" + v.ProjectID + "/spend/" + v.day() }

// Current reports whether this is the week of today.
func (v *WeekView) Current() bool { return v.Week.Start.Equal(runnermodel.WeekStart(v.Now)) }

// triggers: every week is read again by the card's freshness dot, and a
// loading one asks for its prices at once. The current week follows the live
// push: 10 seconds after the last change of a task, because agents change tasks
// many times a minute and only a finished one counts here, and when the waiter
// stored new spend of the project.
func (v *WeekView) triggers() string {
	t := "fresh-refresh from:closest section"
	if v.Loading {
		t = "load, " + t
	}
	if v.Current() {
		t += ", gtd-changed from:body delay:10s, spend-changed-" + v.ProjectID + " from:body, spend-changed from:body, poll-offline-5m from:body"
	}
	return t
}

// sum is the known spend: "≥" when some task has work without a price, "no
// price" when nothing has one, "–" when nothing was recorded.
func (v *WeekView) sum() string {
	w := v.Week
	switch {
	case w.Priced == 0 && len(w.Unknown) == 0:
		return "–"
	case len(w.Unknown) > 0 && w.USD == 0:
		return noPrice
	case len(w.Unknown) > 0:
		return "≥ " + Money(w.USD)
	}
	return Money(w.USD)
}

func (v *WeekView) median() string {
	if v.Week.Priced == 0 {
		return "–"
	}
	return Money(v.Week.MedianUSD)
}

// medianOf says how many tasks the median is over, "4 of 7", when the week has
// tasks without a whole price: those are often the long ones, so the number
// must not read as the whole week's. "" when every recorded task is priced.
func (v *WeekView) medianOf() string {
	w := v.Week
	if w.Priced == 0 || len(w.Unknown) == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d", w.Priced, w.Priced+len(w.Unknown))
}

// known is what an unknown task cost at least.
func known(t *model.TaskSpend) string {
	if t.KnownUSD == 0 {
		return noPrice
	}
	return "≥ " + Money(t.KnownUSD)
}

// weekDay is a day of the week, "15 Dec".
func (v *WeekView) weekDay(day int) string {
	return v.Week.Start.AddDate(0, 0, day).Format("2 Jan")
}

// label names the week in one piece, "14 Dec – 20 Dec".
func (v *WeekView) label() string { return v.weekDay(0) + " – " + v.weekDay(6) }

func (v *WeekView) unknown() string { return fmt.Sprintf("unknown: %d", len(v.Week.Unknown)) }

func (v *WeekView) untracked() string {
	return fmt.Sprintf("no agent work recorded: %d", v.Week.Untracked)
}
