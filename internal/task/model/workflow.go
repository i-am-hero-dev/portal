// Package model provides task domain data structures.
package model

import (
	"fmt"

	"iamhero.dev/pkg/errx"
)

// StatusWorkflow defines the allowed task statuses and valid transitions
// for a project. Each project has exactly one workflow. The workflow
// determines which statuses exist and which status-to-status movements
// are permitted (e.g., "todo" -> "in_progress" is allowed, but
// "todo" -> "done" may not be).
type StatusWorkflow struct {
	Statuses    []string            `bson:"statuses"    json:"statuses"`
	Transitions map[string][]string `bson:"transitions" json:"transitions"`
}

// DefaultWorkflow returns the standard 4-status workflow applied to new projects.
// Statuses: todo -> in_progress -> review -> done.
func DefaultWorkflow() *StatusWorkflow {
	return &StatusWorkflow{
		Statuses: []string{StatusTodo, StatusInProgress, StatusReview, StatusDone},
		Transitions: map[string][]string{
			StatusTodo:       {StatusInProgress},
			StatusInProgress: {StatusTodo, StatusReview},
			StatusReview:     {StatusInProgress, StatusDone},
			StatusDone:       {StatusReview},
		},
	}
}

// IsValidTransition checks whether moving from one status to another is allowed
// by this workflow's transition rules.
func (w *StatusWorkflow) IsValidTransition(from, to string) bool {
	allowed, ok := w.Transitions[from]
	if !ok {
		return false
	}
	for _, s := range allowed {
		if s == to {
			return true
		}
	}
	return false
}

// PathTo returns the shortest list of statuses that leads from one status
// to another by allowed transitions, not counting from: todo → review in the
// default workflow is [in_progress review]. Nil when to is unreachable or
// equal to from.
func (w *StatusWorkflow) PathTo(from, to string) []string {
	if from == to {
		return nil
	}
	prev := map[string]string{from: ""}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range w.Transitions[cur] {
			if _, seen := prev[next]; seen {
				continue
			}
			prev[next] = cur
			if next == to {
				var path []string
				for s := to; s != from; s = prev[s] {
					path = append([]string{s}, path...)
				}
				return path
			}
			queue = append(queue, next)
		}
	}
	return nil
}

// HasStatus reports whether the given status exists in this workflow.
func (w *StatusWorkflow) HasStatus(status string) bool {
	for _, s := range w.Statuses {
		if s == status {
			return true
		}
	}
	return false
}

// Validate checks that the workflow is well-formed:
// - at least 2 statuses
// - no empty status names
// - no duplicate statuses, and not StatusHold, which is built in
// - all transition targets reference statuses that exist in the list
func (w *StatusWorkflow) Validate() error {
	if len(w.Statuses) < 2 {
		return errx.Validation(fmt.Sprintf("workflow must have at least 2 statuses, got %d", len(w.Statuses)))
	}

	seen := make(map[string]bool, len(w.Statuses))
	for _, s := range w.Statuses {
		if s == "" {
			return errx.Validation("workflow status name must not be empty")
		}
		if s == StatusHold {
			return errx.Validation("a workflow cannot have the status \"hold\": every task has it while it waits for something")
		}
		if seen[s] {
			return errx.Validation(fmt.Sprintf("duplicate status %q in workflow", s))
		}
		seen[s] = true
	}

	for from, targets := range w.Transitions {
		if !seen[from] {
			return errx.Validation(fmt.Sprintf("transition source %q is not in statuses list", from))
		}
		targetSeen := make(map[string]bool, len(targets))
		for _, to := range targets {
			if !seen[to] {
				return errx.Validation(fmt.Sprintf("transition target %q (from %q) is not in statuses list", to, from))
			}
			if to == from {
				return errx.Validation(fmt.Sprintf("self-transition not allowed for %q", from))
			}
			if targetSeen[to] {
				return errx.Validation(fmt.Sprintf("duplicate transition from %q to %q", from, to))
			}
			targetSeen[to] = true
		}
	}

	return nil
}
