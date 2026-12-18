package views

import (
	"slices"
	"strconv"
	"strings"

	"iamhero.dev/internal/tasktier"
)

// TaskBlockView is what the task page's Tier block shows.
type TaskBlockView struct {
	TaskID string
	View   tasktier.TaskView
	// Prediction is the state of the latest prediction run in words; empty
	// shows no line. CanPredict shows the "predict again" button.
	Prediction string
	// PredictionBusy: the run is still working; the block polls until it ends.
	PredictionBusy bool
	CanPredict     bool
}

// URL is where the block loads from and posts the owner's pick to.
func (v *TaskBlockView) URL() string { return "/tasks/" + v.TaskID + "/tier" }

// PredictURL is where "predict again" posts.
func (v *TaskBlockView) PredictURL() string { return v.URL() + "/predict" }

// Shown: a task with no confirmed repo and no stored values has no tier, so
// the block is not drawn at all (an empty panel would only be noise).
func (v *TaskBlockView) Shown() bool {
	vals := v.View.Values
	return v.View.Effective.Applies || vals.Owner != "" || vals.Predicted != "" || vals.Actual.StateOrPending() != tasktier.StatePending || len(vals.History) > 0
}

// PanelClass greys the panel when the repo is gone and nothing is gated.
func (v *TaskBlockView) PanelClass() string {
	if v.View.Effective.Applies {
		return "t-panel mt-3"
	}
	return "t-panel mt-3 text-muted-foreground"
}

// FromText says in words whose value is in force.
func (v *TaskBlockView) FromText() string {
	switch v.View.Effective.From {
	case tasktier.FromOwner:
		return "the owner's value"
	case tasktier.FromActual:
		return "the actual tier, read from the diff"
	case tasktier.FromPredicted:
		return "the predicted tier (the diff gives no other)"
	}
	return "no tier yet"
}

// ActualState is the state as the chip shows it.
func (v *TaskBlockView) ActualState() string {
	return strings.ReplaceAll(v.View.Values.Actual.StateOrPending(), "_", " ")
}

// ActualDetail: the head sha(s) and the set version the actual was read under.
func (v *TaskBlockView) ActualDetail() string {
	a := v.View.Values.Actual
	var parts []string
	for _, s := range a.SHAs {
		parts = append(parts, shortSHA(s))
	}
	if a.Version != "" {
		parts = append(parts, "set "+a.Version)
	}
	return strings.Join(parts, " · ")
}

// PickNames are the names the owner may pick: the set in force, plus the
// stored one when it is no longer in the set, so the form shows what is stored.
func (v *TaskBlockView) PickNames() []string {
	names := slices.Clone(v.View.Names)
	if o := v.View.Values.Owner; o != "" && !slices.Contains(names, o) {
		names = append(names, o)
	}
	return names
}

// HistoryCount is the number of history entries as text.
func (v *TaskBlockView) HistoryCount() string { return strconv.Itoa(len(v.View.Values.History)) }

// HistoryNewestFirst is the history, newest on top (stored oldest first).
func (v *TaskBlockView) HistoryNewestFirst() []*tasktier.Change {
	h := make([]*tasktier.Change, 0, len(v.View.Values.History))
	for i := len(v.View.Values.History) - 1; i >= 0; i-- {
		h = append(h, &v.View.Values.History[i])
	}
	return h
}

// taskTierTriggers: the freshness dot, the task's live push, the slow poll
// while the stream is down (the same triggers every live card of the task
// page uses; no filter expressions, the CSP forbids them).
// While a prediction runs the block also asks every 3 s: the model's answer is
// written by the waiter and may not push to this page.
func taskTierTriggers(v *TaskBlockView) string {
	t := "fresh-refresh, task-changed-" + v.TaskID + " from:body, poll-offline-5m from:body"
	if v.PredictionBusy {
		t += ", every 3s"
	}
	return t
}

func joinNames(n []string) string { return strings.Join(n, ", ") }

func byName(c *tasktier.Change) string {
	if c.ByName == "" {
		return ""
	}
	return " (" + c.ByName + ")"
}
