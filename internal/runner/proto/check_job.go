package proto

import "time"

// Code-rules check jobs: the rules of the repo run on a pull request head merged into a
// base. They have paths of their own, so a runner that does not know them never asks for
// one and cannot take it for a test command. PathRulesLease is a long poll: 200 with a
// RulesJob or 204. PathRulesReportFmt takes a RulesReport; 404 = the job is not this
// machine's any more.
const (
	PathRulesLease     = "/api/runner/v1/checks/lease"
	PathRulesReportFmt = "/api/runner/v1/checks/%s/report"
)

// States of a check job. A report carries RulesRunning (a sign of life), RulesWaiting
// (given back before it started) or one of the last four, the outcomes.
const (
	RulesWaiting  = "waiting"
	RulesLeased   = "leased" // given out, not started yet
	RulesRunning  = "running"
	RulesClean    = "clean"
	RulesFindings = "findings"
	RulesSkipped  = "skipped" // there was nothing to check
	RulesError    = "error"   // it could not be checked; the reason says why
)

const (
	// MaxRulesLines and MaxRulesRunes bound the findings of one report.
	MaxRulesLines = 20
	MaxRulesRunes = 4000
	// RulesTime is the time limit of a check job.
	RulesTime = 10 * time.Minute
)

// RulesJob is a check of the commit Head merged into the commit Base.
type RulesJob struct {
	ID           string `json:"id"`
	Lease        int64  `json:"lease"`
	Repo         string `json:"repo"`
	Number       int    `json:"number"` // of the pull request
	Head         string `json:"head"`
	Base         string `json:"base"`
	LimitSeconds int    `json:"limitSeconds"`
}

// RulesReport is what a machine says about its check job. Findings goes with
// RulesFindings alone, Reason with RulesError.
type RulesReport struct {
	Lease    int64  `json:"lease"`
	State    string `json:"state"`
	Findings string `json:"findings,omitempty"`
	Reason   string `json:"reason,omitempty"`
}
