package model

// agentSteps are the pipeline nodes that run an agent session and so have a
// price; verify runs commands only.
var agentSteps = map[string]bool{"agent": true, "review": true}

// CostRuns are the runs of one task that were read for its price.
type CostRuns struct {
	Runs []*Run
	// Capped: the task has more runs than were read.
	Capped bool
}

// RunCost is the price of one run's agent sessions.
type RunCost struct {
	// USD sums the steps whose price the runner reported.
	USD float64
	// Unknown counts finished agent steps without a price (an older runner,
	// a CLI that reported none, a session that was killed). Above zero, USD
	// is a lower bound, never the whole.
	Unknown int
	// Models sums the token use per model of the steps that reported it.
	Models []StepModel `json:"models,omitempty"`
	// TokensUnknown counts finished agent or review steps without token
	// use (an older runner or CLI). Above zero, Models is a lower bound.
	TokensUnknown int `json:"tokens_unknown,omitempty"`
}

// CostOf sums the reported prices of the run's agent and review steps; a
// price on any other step (stored before ValidSteps refused it) is ignored.
// Tokens are summed per model the same way, with their own unknown count.
// A step still running has no price yet and is not counted as unknown.
func CostOf(steps []RunStep) RunCost {
	var c RunCost
	for i := range steps {
		s := &steps[i]
		if agentSteps[s.Name] {
			switch {
			case len(s.Models) > 0:
				c.Models = AddModels(c.Models, s.Models)
			case s.Status != StepRunning:
				c.TokensUnknown++
			}
		}
		switch {
		case s.CostUSD != nil && agentSteps[s.Name]:
			c.USD += *s.CostUSD
		case agentSteps[s.Name] && s.Status != StepRunning:
			c.Unknown++
		}
	}
	return c
}

// Cost is the price of the run. A hosted session reports no steps: its price
// is the sum of its turns. It counts as unknown when some turn is missing from
// the sum, or when it ended without any price.
func (r *Run) Cost() RunCost {
	c := CostOf(r.Steps)
	for i := range r.Steps {
		if agentSteps[r.Steps[i].Name] {
			return c
		}
	}
	if r.SessionHigh == 0 {
		return c // no session event: no hosted agent worked
	}
	c.USD += r.Hosted.CostUSD
	c.Models = AddModels(c.Models, r.Hosted.Usage)
	if !IsLive(r.State) && len(r.Hosted.Usage) == 0 {
		c.TokensUnknown++
	}
	if !r.Hosted.CostWhole || r.Hosted.CostUSD == 0 && !IsLive(r.State) {
		c.Unknown++
	}
	return c
}
