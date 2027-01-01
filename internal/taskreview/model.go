// Package taskreview checks the tasks agents create against the project PRD.
// An agent-made task in a project with a PRD is marked pending when it is
// created (task service) and cannot be claimed; a Temporal workflow then asks a
// model whether the task serves the project's goals and applies the verdict:
// fits, partly (the scope is rewritten), not now (someday) or against the goals
// (cancelled), each with the reason in a comment. The owner can reverse every
// verdict. A review that cannot finish lets the task through (fail open).
package taskreview

// Names of the workflow and its activities as registered on the waiter.
const (
	WorkflowName        = "TaskReview"
	ReviewActivity      = "TaskReviewRun"
	UnavailableActivity = "TaskReviewUnavailable"
)

// Model is the Claude model of the review: it reads the whole PRD and judges
// one task, which is worth more than the small tier prediction.
const Model = "claude-sonnet-5-5"

// DailyLimit is how many reviews one tenant gets per UTC day. Past it a new
// task is let through unreviewed and says so, so a runaway agent cannot run up
// the model bill.
const DailyLimit = 40

const (
	attempts  = 3    // how often an invalid answer is put back to the model
	maxTokens = 4096 // a rewritten scope is the longest part of an answer
)

// Input is the workflow's input: which task and which review run of it.
type Input struct {
	TenantID string
	TaskID   string
	Gen      string
}

// Verdict is a validated model answer.
type Verdict struct {
	// State is one of the task model's PRDReview* verdict states.
	State  string
	Reason string
	// Title and Description are the new scope of a "partly" verdict.
	Title       string
	Description string
}
