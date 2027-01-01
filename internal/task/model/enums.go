package model

import "slices"

// Task type enum values. Default type for new tasks is TypeChore.
const (
	TypeFeature  = "feature"
	TypeBug      = "bug"
	TypeRefactor = "refactor"
	TypeChore    = "chore"
	TypeResearch = "research"
	TypeDocs     = "docs"
)

// allTypes is the canonical ordered list of valid task types. It is the
// single source of truth for both AllTypes() and the IsValidType guard,
// ensuring deterministic iteration order regardless of Go map randomisation.
var allTypes = []string{TypeFeature, TypeBug, TypeRefactor, TypeChore, TypeResearch, TypeDocs}

// validTypes is derived from allTypes so the two can never diverge.
var validTypes = func() map[string]bool {
	m := make(map[string]bool, len(allTypes))
	for _, t := range allTypes {
		m[t] = true
	}
	return m
}()

// Priority enum values. Default priority for new tasks is PriorityMedium.
const (
	PriorityLow      = "low"
	PriorityMedium   = "medium"
	PriorityHigh     = "high"
	PriorityCritical = "critical"
)

// allPriorities is the canonical ordered list of valid priority values.
var allPriorities = []string{PriorityLow, PriorityMedium, PriorityHigh, PriorityCritical}

// validPriorities is derived from allPriorities so the two can never diverge.
var validPriorities = func() map[string]bool {
	m := make(map[string]bool, len(allPriorities))
	for _, p := range allPriorities {
		m[p] = true
	}
	return m
}()

// Task status enum values. StatusTodo is the initial status for new tasks.
// StatusReview was added in Story 3.3 as part of the default 4-status workflow.
const (
	StatusTodo       = "todo"
	StatusInProgress = "in_progress"
	StatusReview     = "review"
	StatusDone       = "done"
	// StatusCancelled is built in and lives outside project workflows: any
	// task can be cancelled (with a reason) and reactivated, whatever the
	// project's transition rules say. Like done, it closes the task.
	StatusCancelled = "cancelled"
	// StatusSomeday is the GTD someday/maybe list at task level (HERO-147):
	// an idea worth keeping that nobody has committed to. Built in like
	// cancelled, outside project workflows. It is open (not closed) but
	// parked: never a next action, never claimable, it does not hold a
	// parent open, and the weekly review lists it to promote or drop.
	StatusSomeday = "someday"
)

// OutsideWorkflow reports whether every task can have the status, whatever the
// workflow of its project says.
func OutsideWorkflow(status string) bool {
	return status == StatusCancelled || status == StatusSomeday || status == StatusHold
}

// IsParked reports whether a task is on the someday/maybe list.
func IsParked(status string) bool { return status == StatusSomeday }

// IsClosed reports whether a status ends the task: done or cancelled.
// Open-task checks (views, dependencies, progress) use this, not == done.
func IsClosed(status string) bool { return slices.Contains(closedStatuses, status) }

// closedStatuses are the statuses that end a task. IsClosed and ClosedStatuses
// both read it, so Go checks and Mongo filters cannot disagree.
var closedStatuses = []string{StatusDone, StatusCancelled}

// ClosedStatuses returns a copy of the closed statuses, for a Mongo
// {$nin: ClosedStatuses()} (open tasks) or {$in: ...} (closed tasks) filter.
func ClosedStatuses() []string { return slices.Clone(closedStatuses) }

// allStatuses is the canonical ordered list of valid status values.
var allStatuses = []string{StatusTodo, StatusInProgress, StatusReview, StatusDone}

// validStatuses is derived from allStatuses so the two can never diverge.
var validStatuses = func() map[string]bool {
	m := make(map[string]bool, len(allStatuses))
	for _, s := range allStatuses {
		m[s] = true
	}
	return m
}()

// IsValidType reports whether t is a recognised task type.
func IsValidType(t string) bool { return validTypes[t] }

// IsValidPriority reports whether p is a recognised priority value.
func IsValidPriority(p string) bool { return validPriorities[p] }

// IsValidStatus reports whether s is a recognised task status.
func IsValidStatus(s string) bool { return validStatuses[s] }

// AllTypes returns a copy of all valid task type strings in declaration order.
// Callers may safely mutate the returned slice without affecting internal state.
func AllTypes() []string {
	out := make([]string, len(allTypes))
	copy(out, allTypes)
	return out
}

// AllPriorities returns a copy of all valid priority strings in declaration order.
func AllPriorities() []string {
	out := make([]string, len(allPriorities))
	copy(out, allPriorities)
	return out
}

// AllStatuses returns a copy of all valid status strings in declaration order.
func AllStatuses() []string {
	out := make([]string, len(allStatuses))
	copy(out, allStatuses)
	return out
}
