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
	// CostUSD is the price of the agent sessions of this step as the agent
	// CLI reported it (API-list price, also on a subscription). Nil: the
	// step ran no agent (verify) or the CLI reported no price.
	CostUSD *float64 `bson:"costUSD,omitempty" json:"costUSD,omitempty"`
	// Models is the token use per model of the same sessions (empty: no
	// agent ran, or an older runner or CLI reported none).
	Models []StepModel `bson:"models,omitempty" json:"models,omitempty"`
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
	// maxStepCostUSD is far above any run budget (a run is capped at a few
	// dollars); a bigger number is a broken or hostile runner.
	maxStepCostUSD = 10000
)

var stepNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidSteps checks a runner's step list before it is stored. Only agent
// and review steps run an agent and may carry a price; a price on any other
// step (verify) would inflate the task's spend.
func ValidSteps(steps []RunStep) bool {
	if len(steps) > MaxRunSteps {
		return false
	}
	for _, s := range steps {
		if !stepNameRe.MatchString(s.Name) || s.Try < 1 || s.Try > 100 ||
			!slices.Contains(StepStatuses, s.Status) || len(s.Result) > maxStepResultLen ||
			(s.CostUSD != nil && (!agentSteps[s.Name] || *s.CostUSD < 0 || *s.CostUSD > maxStepCostUSD)) ||
			(len(s.Models) > 0 && (!agentSteps[s.Name] || !ValidModels(s.Models))) {
			return false
		}
	}
	return true
}
