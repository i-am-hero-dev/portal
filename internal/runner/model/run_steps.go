package model

import (
	"regexp"
	"slices"
	"time"
)

// A RunStep is one pass through one node of an auto run's pipeline: the
// agent's second try, the first verify. The runner sends the whole list
// with each report, so the task page shows what ran, in what order, with
// what result, instead of only the one-line Step text.
type RunStep struct {
	// Name is the pipeline node ("agent", "verify").
	Name string `bson:"name" json:"name"`
	// Try counts the passes through this node, from 1.
	Try int `bson:"try" json:"try"`
	// Status is one of StepStatuses.
	Status    string     `bson:"status"            json:"status"`
	StartedAt time.Time  `bson:"startedAt"         json:"startedAt"`
	EndedAt   *time.Time `bson:"endedAt,omitempty" json:"endedAt,omitempty"`
	// Result is a short outcome made by the runner ("exit 0", "5 errors").
	// It is shown as text, never as markup.
	Result string `bson:"result,omitempty" json:"result,omitempty"`
}

// Step statuses: running until the node returns, then ok or failed.
const (
	StepRunning = "running"
	StepOK      = "ok"
	StepFailed  = "failed"
)

// StepStatuses are the statuses a runner may report.
var StepStatuses = []string{StepRunning, StepOK, StepFailed}

// Limits on what a runner may report: a run has at most 2·max_tries+4
// graph steps, so 40 leaves room; names are node ids.
const (
	MaxRunSteps      = 40
	maxStepResultLen = 120
)

var stepNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidSteps checks a runner's step list before it is stored.
func ValidSteps(steps []RunStep) bool {
	if len(steps) > MaxRunSteps {
		return false
	}
	for _, s := range steps {
		if !stepNameRe.MatchString(s.Name) || s.Try < 1 || s.Try > 100 ||
			!slices.Contains(StepStatuses, s.Status) || len(s.Result) > maxStepResultLen {
			return false
		}
	}
	return true
}
