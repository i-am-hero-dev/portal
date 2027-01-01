package views

import "fmt"

// shownTasks is how many tasks of a bar are listed before "N more".
const shownTasks = 8

// first are the tasks listed at once. One task too many is shown as well: the
// line that hides it would take the same place.
func (v *ChartView) first() []ChartTask {
	if len(v.Tasks) <= shownTasks+1 {
		return v.Tasks
	}
	return v.Tasks[:shownTasks]
}

// rest are the ones behind "N more".
func (v *ChartView) rest() []ChartTask { return v.Tasks[len(v.first()):] }

// more names the rest and what they cost.
func (v *ChartView) more() string {
	var usd float64
	var toks int64
	for _, t := range v.rest() {
		usd += t.USD
		toks += t.Tokens
	}
	return fmt.Sprintf("%d more · %s", len(v.rest()), v.amount(usd, toks))
}

// moreID is the same for the same bar only, so its open list stays open
// through a refresh and another bar starts closed.
func (v *ChartView) moreID() string { return fmt.Sprintf("pchart-more-%d", v.bar().At.Unix()) }

// about says what the chosen bar is made of.
func (v *ChartView) about() string {
	switch {
	case v.bar().Later:
		return "not yet"
	case len(v.Tasks) == 0:
		return "no agent work"
	}
	return plural(len(v.Tasks), "task", "tasks")
}

// share is the task's part of the bar's dollars.
func (v *ChartView) share(t *ChartTask) string {
	if v.bar().USD == 0 || t.USD == 0 {
		return ""
	}
	return fmt.Sprintf("%.0f%%", t.USD/v.bar().USD*100)
}
