// Package service — transition_error.go explains a refused status change.
package service

import (
	"errors"
	"fmt"
	"strings"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// transitionError says where the task is and where it may go, so an agent
// (or a person in a form) can fix the call in one step (HERO-69):
// "invalid status transition: cannot move todo → review; allowed from todo:
// in_progress, cancelled". It still matches task.ErrInvalidTransition.
func transitionError(wf *model.StatusWorkflow, from, to string) error {
	if isBuiltIn(from) {
		return reactivationError(wf, from, to)
	}
	allowed := append(append([]string{}, wf.Transitions[from]...), model.StatusCancelled, model.StatusSomeday)
	detail := fmt.Sprintf("cannot move %s → %s; allowed from %s: %s", from, to, from, strings.Join(allowed, ", "))
	if path := wf.PathTo(from, to); len(path) > 1 {
		detail += "; to reach " + to + " go through " + strings.Join(path[:len(path)-1], " → ")
	}
	return task.ErrInvalidTransition.Wrap(errors.New(detail))
}

// isBuiltIn: cancelled and someday exist outside the project's workflow.
func isBuiltIn(status string) bool {
	return status == model.StatusCancelled || status == model.StatusSomeday
}

// reactivationError is transitionError for a cancelled or someday task: it may
// go to every workflow status but done, and gets there through work.
func reactivationError(wf *model.StatusWorkflow, from, to string) error {
	var allowed []string
	for _, st := range wf.Statuses {
		if st != model.StatusDone && !isBuiltIn(st) {
			allowed = append(allowed, st)
		}
	}
	starts := allowed
	if wf.HasStatus(model.StatusInProgress) {
		starts = append([]string{model.StatusInProgress}, allowed...)
	}
	way := ""
	for _, first := range starts {
		if path := wf.PathTo(first, to); len(path) > 0 {
			way = "; to reach " + to + " go through " + strings.Join(append([]string{first}, path[:len(path)-1]...), " → ")
			break
		}
	}
	if from == model.StatusSomeday {
		allowed = append(allowed, model.StatusCancelled)
	}
	return task.ErrInvalidTransition.Wrap(fmt.Errorf("cannot move %s → %s; allowed from %s: %s%s",
		from, to, from, strings.Join(allowed, ", "), way))
}
