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
	allowed := append(append([]string{}, wf.Transitions[from]...), model.StatusCancelled, model.StatusSomeday)
	detail := fmt.Sprintf("cannot move %s → %s; allowed from %s: %s", from, to, from, strings.Join(allowed, ", "))
	if path := wf.PathTo(from, to); len(path) > 1 {
		detail += "; to reach " + to + " go through " + strings.Join(path[:len(path)-1], " → ")
	}
	return task.ErrInvalidTransition.Wrap(errors.New(detail))
}
