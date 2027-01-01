// Package model — prod_check.go: the machine check of a @prod scenario
// (HERO-145). iamhero runs it itself, so it is evidence the agent cannot write.
package model

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ProdSpec is what a @prod scenario asks for: GET URL, and the status and/or
// body text the response must have.
type ProdSpec struct {
	URL    string
	Status int    // 0: any status
	Body   string // "": any body
}

var (
	specStatusRe = regexp.MustCompile(`^expect status ([1-5][0-9]{2})$`)
	specBodyRe   = regexp.MustCompile(`^expect body contains "([^"]+)"$`)
)

// ParseProdSpec reads the check lines of a @prod scenario. ok is false when
// the text is not a @prod scenario with a URL and an expectation (ParseScenario
// already refused those on save, so this only guards old or odd data).
func ParseProdSpec(text string) (ProdSpec, bool) {
	p, err := ParseScenario(text)
	if err != nil || p.Tag != "prod" {
		return ProdSpec{}, false
	}
	spec := ProdSpec{URL: p.URL}
	for _, raw := range strings.Split(text, "\n") {
		line := keywordRe.ReplaceAllString(strings.TrimSpace(raw), "")
		if m := specStatusRe.FindStringSubmatch(line); m != nil {
			spec.Status, _ = strconv.Atoi(m[1]) //nolint:errcheck // three digits by the regexp
		}
		if m := specBodyRe.FindStringSubmatch(line); m != nil {
			spec.Body = m[1]
		}
	}
	return spec, spec.Status != 0 || spec.Body != ""
}

// ProdCheck is the result of one machine check, stored on the task.
type ProdCheck struct {
	RunID      string `bson:"runID,omitempty" json:"runID,omitempty"`
	ScenarioID string `bson:"scenarioID" json:"scenarioID"`
	URL        string `bson:"url"        json:"url"`
	Pass       bool   `bson:"pass"       json:"pass"`
	Status     int    `bson:"status"     json:"status"` // 0: no response
	// Excerpt is the start of the body (at most ExcerptChars), for the owner.
	Excerpt string `bson:"excerpt,omitempty" json:"excerpt,omitempty"`
	// Reason says why it failed: a request error or the unmet expectation.
	Reason string    `bson:"reason,omitempty" json:"reason,omitempty"`
	At     time.Time `bson:"at"     json:"at"`
	// DurationMs, Bytes and ContentType describe the response for the
	// exchange block (HERO-239). Bytes counts what was read, at most MaxBody.
	DurationMs  int64  `bson:"durationMs,omitempty"  json:"durationMs,omitempty"`
	Bytes       int    `bson:"bytes,omitempty"       json:"bytes,omitempty"`
	ContentType string `bson:"contentType,omitempty" json:"contentType,omitempty"`
	// History is the scenario's last HistoryRuns runs, oldest first, this run
	// included — the "last 24 runs" strip. Kept on the check so one $set of
	// prodChecks stays the only write.
	History []ProdRun `bson:"history,omitempty" json:"history,omitempty"`
}

// ProdRun is one past run in a check's history.
type ProdRun struct {
	Pass   bool      `bson:"pass"   json:"pass"`
	Status int       `bson:"status" json:"status"`
	At     time.Time `bson:"at"     json:"at"`
}

// HistoryRuns caps a check's history.
const HistoryRuns = 24

// WithHistory returns the new check with the previous check's history plus
// this run, cut to the newest HistoryRuns. prev may be nil (first run). cur is
// taken by value on purpose: the result is a new check, the caller's is untouched.
func WithHistory(prev *ProdCheck, cur ProdCheck) ProdCheck { //nolint:gocritic // value in, value out: a copy is the point
	var h []ProdRun
	if prev != nil {
		h = append(h, prev.History...)
	}
	h = append(h, ProdRun{Pass: cur.Pass, Status: cur.Status, At: cur.At})
	if len(h) > HistoryRuns {
		h = h[len(h)-HistoryRuns:]
	}
	cur.History = h
	return cur
}

// ExcerptChars caps the stored body excerpt.
const ExcerptChars = 300

// ProdScenarios are the task's @prod scenarios with their parsed checks.
func (t *Task) ProdScenarios() map[string]ProdSpec {
	out := map[string]ProdSpec{}
	for i := range t.Scenarios {
		if t.Scenarios[i].Tag != "prod" {
			continue
		}
		if spec, ok := ParseProdSpec(t.Scenarios[i].Text); ok {
			out[t.Scenarios[i].ID] = spec
		}
	}
	return out
}

// ProdCheckOf is the stored machine check of a scenario, or nil. Like
// CICheckOf it only counts while it still answers the scenario as it is now
// (HERO-252): the scenario must still be @prod, its URL must be the one that
// was checked, and the text must not have been edited after the check ran
// (an edit can change the expected status or body, which the check does not
// store, so a check older than the edit is stale and the run is due again).
func (t *Task) ProdCheckOf(id string) *ProdCheck {
	for i := range t.ProdChecks {
		if t.ProdChecks[i].ScenarioID != id {
			continue
		}
		c := &t.ProdChecks[i]
		for j := range t.Scenarios {
			sc := &t.Scenarios[j]
			if sc.ID != id {
				continue
			}
			spec, ok := ParseProdSpec(sc.Text)
			if sc.Tag != "prod" || !ok || spec.URL != c.URL || c.At.Before(sc.UpdatedAt) {
				return nil
			}
			return c
		}
		return nil // the scenario is gone
	}
	return nil
}

// UncheckedSince names the scenarios that iamhero can check on production, has not
// checked since then, and that the owner said nothing about. Not deployed: no check
// counts, so it is every one that the owner said nothing about. Deployed at an unknown
// (zero) time: any check counts, so it is none.
func (t *Task) UncheckedSince(since time.Time, deployed bool) []string {
	if deployed && since.IsZero() {
		return nil
	}
	specs := t.ProdScenarios()
	var out []string
	for i := range t.Scenarios {
		id := t.Scenarios[i].ID
		if _, ok := specs[id]; !ok || t.VerdictOf(id) != nil {
			continue
		}
		if c := t.ProdCheckOf(id); !deployed || c == nil || c.At.Before(since) {
			out = append(out, id)
		}
	}
	return out
}

// LiveProdChecks are the stored machine checks that still answer their
// scenario (see ProdCheckOf), in scenario order.
func (t *Task) LiveProdChecks() []ProdCheck {
	var out []ProdCheck
	for i := range t.Scenarios {
		if c := t.ProdCheckOf(t.Scenarios[i].ID); c != nil {
			out = append(out, *c)
		}
	}
	return out
}

// WithMachineChecks returns the answers with each machine-checked scenario's
// answer replaced by the machine result (prod_check evidence): the check
// iamhero ran outranks what the agent said about it.
func WithMachineChecks(answers []ScenarioResult, checks []ProdCheck) []ScenarioResult {
	if len(checks) == 0 {
		return answers
	}
	out := make([]ScenarioResult, 0, len(answers)+len(checks))
	byID := map[string]bool{}
	for i := range checks {
		byID[checks[i].ScenarioID] = true
	}
	for i := range answers {
		if !byID[answers[i].ID] {
			out = append(out, answers[i])
		}
	}
	for i := range checks {
		r := "fail"
		if checks[i].Pass {
			r = "pass"
		}
		out = append(out, ScenarioResult{ID: checks[i].ScenarioID, Result: r, EvidenceKind: "prod_check", Confidence: 100, Evidence: "iamhero ran the check"})
	}
	return out
}
