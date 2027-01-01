package views

import (
	"fmt"
	"time"

	"iamhero.dev/internal/spend/model"
)

// EstimateView is the data of the estimate row: one estimate per tier in force.
type EstimateView struct {
	TaskID    string
	Version   string // of the tier set in force now
	Estimates []model.Estimate
}

// URL is the fragment's own address (refresh).
func (v *EstimateView) URL() string { return "/tasks/" + v.TaskID + "/estimate" }

// triggers: a change of the task or of its tier. The numbers themselves are
// counted every few minutes and need no push.
func (v *EstimateView) triggers() string {
	return "fresh-refresh, tier-changed from:body, task-panel-tier-" + v.TaskID + " from:body, task-changed-" + v.TaskID + " from:body, task-changed from:body, poll-offline-5m from:body"
}

func (v *EstimateView) helpID() string { return "estimate-help-" + v.TaskID }

// estimateRange is "half cost $1.39–$5.88".
func estimateRange(e *model.Estimate) string {
	return fmt.Sprintf("half cost %s–%s", Money(e.P25USD), Money(e.P75USD))
}

func estimateFrom(e *model.Estimate) string { return plural(e.Known, "done task", "done tasks") }

// tooFew is why there is no number.
func tooFew(e *model.Estimate) string {
	return fmt.Sprintf("%d of %d done tasks with a known spend", e.Known, model.EstimateMin)
}

func leftOut(e *model.Estimate) string { return fmt.Sprintf("%d left out", e.LeftOut) }

// older is how many tasks behind the number are not in the list.
func older(e *model.Estimate) int { return e.Known - len(e.Tasks) }

// otherRules counts the listed tasks closed under another version of the tier rules.
func (v *EstimateView) otherRules(e *model.Estimate) int {
	n := 0
	for i := range e.Tasks {
		if e.Tasks[i].Version != v.Version {
			n++
		}
	}
	return n
}

func hasHave(n int) string {
	if n == 1 {
		return "has"
	}
	return "have"
}

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// counted is when the numbers were made; "" before the first count.
func (v *EstimateView) counted() string {
	for i := range v.Estimates {
		if at := v.Estimates[i].CountedAt; !at.IsZero() {
			return at.UTC().Format("2006-01-02 15:04") + " UTC"
		}
	}
	return ""
}

// counted is the end of the sheet's last sentence.
func counted(v *EstimateView) string {
	if at := v.counted(); at != "" {
		return ", last at " + at
	}
	return ""
}
