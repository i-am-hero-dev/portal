// Package model holds the spend of a task as the task page and MCP show it.
package model

import (
	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// Spend is what a task cost, split by where the work ran.
type Spend struct {
	// Runs is the price of the task's auto runs; RunCount how many runs.
	Runs     runnermodel.RunCost `json:"runs"`
	RunCount int                 `json:"run_count"`
	// RunsCapped: the task has more runs than are read; Runs and RunCount
	// cover only the newest ones, so the total is a lower bound.
	RunsCapped bool `json:"runs_capped"`
	// Sessions is the task's share of the agent sessions that claimed or reviewed it.
	Sessions eventmodel.TaskUsage `json:"sessions"`
	// ReviewsToday are the runs among Runs that iamhero started today (UTC) to
	// review the task.
	ReviewsToday ReviewSpend `json:"reviews_today"`
	// ReviewPrices is the price of each hosted review by the session id of its
	// reviewer. One without a price is missing.
	ReviewPrices map[string]ReviewPrice `json:"-"`
}

// ReviewPrice is what one hosted review cost.
type ReviewPrice struct {
	USD   float64
	Floor bool // some of it has no price: it cost at least USD
}

// ReviewSpend is what the hosted reviews of a day cost.
type ReviewSpend struct {
	USD   float64 `json:"usd"`
	Count int     `json:"count"`
	// Unknown counts those that have no full price; above zero, USD is a lower bound.
	Unknown int `json:"unknown,omitempty"`
}

// TotalUSD is the sum of every part with a known price.
func (s *Spend) TotalUSD() float64 { return s.Runs.USD + s.Sessions.USD }

// Partial reports whether some part has no price, so the total is a lower
// bound: a finished run step without a price, a session sent by a hook that
// reports no usage or not summed yet, answers of a model without a price, or runs beyond the
// number read.
func (s *Spend) Partial() bool {
	return s.RunsCapped || s.Runs.Unknown > 0 || s.Sessions.Unknown > 0 || s.Sessions.Unsummed > 0 || s.Sessions.UnpricedAnswers > 0
}

// Empty reports whether nothing ran on the task: no run, no linked session.
func (s *Spend) Empty() bool { return s.RunCount == 0 && s.Sessions.Sessions == 0 }
