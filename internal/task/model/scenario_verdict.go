// Package model — scenario_verdict.go: the owner's verdict on each scenario
// of a task in review (HERO-142).
package model

import (
	"slices"
	"strings"
	"time"
)

// Verdict values.
const (
	VerdictAccepted = "accepted"
	VerdictRejected = "rejected"
)

// ScenarioVerdict is the owner's judgement of one scenario against the
// latest report's answer. A new report clears the verdicts: new answers
// are judged again. Claimed keeps what the agent said (result and evidence
// kind) at the time, for the calibration stats (HERO-143).
type ScenarioVerdict struct {
	ID      string `bson:"id"      json:"id"`
	Verdict string `bson:"verdict" json:"verdict"`
	Note    string `bson:"note,omitempty" json:"note,omitempty"`
	Claimed string `bson:"claimed,omitempty" json:"claimed,omitempty"` // "pass/test", "" when unanswered
	// Agent is who sent the answer judged here and Confidence what it said
	// (0-100), both kept at verdict time for the calibration page (HERO-143).
	// Empty / 0 on verdicts given before they were kept.
	Agent      string `bson:"agent,omitempty"      json:"agent,omitempty"`
	Confidence int    `bson:"confidence,omitempty" json:"confidence,omitempty"`
	// ConfidenceSet is true when the agent really sent a confidence: an
	// omitted one is not a 0 and must stay out of the confidence buckets.
	ConfidenceSet bool      `bson:"confidenceSet,omitempty" json:"confidenceSet,omitempty"`
	By            string    `bson:"by"      json:"by"`
	ByID          string    `bson:"byID"    json:"byID"`
	At            time.Time `bson:"at"      json:"at"`
	// Heads are the pull request heads that the owner's page showed, "owner/name@sha": a @ci
	// scenario is accepted for those commits only. Empty for the other tags, without an open
	// pull request, and on verdicts given before they were kept.
	Heads []string `bson:"heads,omitempty" json:"heads,omitempty"`
}

// HeadKey is how Heads names one head.
func HeadKey(repo, sha string) string { return strings.ToLower(repo) + "@" + sha }

// AcceptedFor says whether the verdict accepts the scenario for the head sha of repo.
func (v *ScenarioVerdict) AcceptedFor(repo, sha string) bool {
	return v.Verdict == VerdictAccepted && sha != "" && slices.Contains(v.Heads, HeadKey(repo, sha))
}

// MaxVerdictHistory caps Task.VerdictHistory.
const MaxVerdictHistory = 500

// VerdictOf returns the verdict on scenario id, or nil.
func (t *Task) VerdictOf(id string) *ScenarioVerdict {
	for i := range t.Verdicts {
		if t.Verdicts[i].ID == id {
			return &t.Verdicts[i]
		}
	}
	return nil
}
