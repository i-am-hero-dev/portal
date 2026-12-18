// Package model — stale_config.go provides configurable staleness thresholds
// per task status. Different statuses have different "normal" durations: active
// work (in_progress) should not stall as long as backlog items (todo).
package model

import taskmodel "iamhero.dev/internal/task/model"

// StaleThresholds defines how many days a task can stay in each status
// before being flagged as stale. Zero means the status is never stale
// (e.g., "done" is a terminal state).
type StaleThresholds struct {
	TodoDays       int
	InProgressDays int
	ReviewDays     int
}

// DefaultStaleThresholds returns the default staleness thresholds:
// todo=14 days, in_progress=7 days, review=5 days.
func DefaultStaleThresholds() StaleThresholds {
	return StaleThresholds{
		TodoDays:       14,
		InProgressDays: 7,
		ReviewDays:     5,
	}
}

// ThresholdForStatus returns the staleness threshold in days for the given
// task status. Returns 0 for "done" (terminal state, never stale) and for
// any unrecognised status.
func (st StaleThresholds) ThresholdForStatus(status string) int {
	switch status {
	case taskmodel.StatusTodo:
		return st.TodoDays
	case taskmodel.StatusInProgress:
		return st.InProgressDays
	case taskmodel.StatusReview:
		return st.ReviewDays
	default:
		return 0
	}
}
