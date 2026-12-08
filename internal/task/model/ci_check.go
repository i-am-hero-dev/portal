// Package model — ci_check.go: the GitHub check run of a @ci scenario
// (HERO-144). GitHub, not the agent, says whether it passed, so it is machine
// evidence of kind "ci", like the @prod check iamhero runs itself.
package model

import (
	"strings"
	"time"
)

// MaxCheckNameLen bounds a check run name (GitHub's own limit is 100).
const MaxCheckNameLen = 100

// ghRunPrefix is where a stored run URL must start; anything else is dropped
// at write time and ignored again at render time.
const ghRunPrefix = "https://github.com/"

// ParseCIName reads the `check: <name>` line of a @ci scenario. ok is false
// when the text is not a @ci scenario with a check name (ParseScenario
// refuses those on save, so this only guards old or odd data).
func ParseCIName(text string) (name string, ok bool) {
	p, err := ParseScenario(text)
	if err != nil || p.Tag != "ci" {
		return "", false
	}
	for _, raw := range strings.Split(text, "\n") {
		line := keywordRe.ReplaceAllString(strings.TrimSpace(raw), "")
		if checkRe.MatchString(line) {
			name = strings.TrimSpace(strings.TrimPrefix(line, "check:"))
			break
		}
	}
	return name, name != ""
}

// CICheck is the last GitHub check run seen for a @ci scenario.
type CICheck struct {
	ScenarioID string `bson:"scenarioID" json:"scenarioID"`
	// Name is the check run name it was matched on.
	Name       string `bson:"name"       json:"name"`
	Pass       bool   `bson:"pass"       json:"pass"`
	Conclusion string `bson:"conclusion" json:"conclusion"` // GitHub's word: success, failure, ...
	// URL is the run's page on github.com; "" when GitHub sent anything else.
	URL string `bson:"url,omitempty" json:"url,omitempty"`
	SHA string `bson:"sha"           json:"sha"`
	// AppID is the GitHub App that made the run (check_run.app.id), kept so
	// the owner can see whose word the evidence is (HERO-263).
	AppID int64     `bson:"appID,omitempty" json:"appID,omitempty"`
	At    time.Time `bson:"at"            json:"at"` // when the run completed
	// CommitUnix is the commit's own timestamp, unix seconds (0 when GitHub
	// sent none; an int keeps the struct cheap to pass by value).
	CommitUnix int64 `bson:"commitUnix,omitempty" json:"commitUnix,omitempty"`
}

// ciNewer is true when the new run is strictly newer than the stored one.
func ciNewer(prevCommit int64, prevAt time.Time, newCommit int64, newAt time.Time) bool {
	if prevCommit != 0 && newCommit != 0 && prevCommit != newCommit {
		return newCommit > prevCommit
	}
	return newAt.After(prevAt)
}

// CIRun is a completed check run, reduced to what a @ci scenario needs.
type CIRun struct {
	Name, Conclusion, URL, SHA string
	At                         time.Time
	CommitUnix                 int64
	AppID                      int64
}

// CIConclusion maps GitHub's conclusion to a result. store is false for
// "neutral", "skipped" and "cancelled": the run says nothing about the scenario
// (a cancelled run was usually superseded by a newer push, HERO-241).
func CIConclusion(conclusion string) (pass, store bool) {
	switch conclusion {
	case "success":
		return true, true
	case "neutral", "skipped", "cancelled":
		return false, false
	}
	return false, true // failure, timed_out, action_required, stale...
}

// CIScenarios are the task's @ci scenarios with their check names.
func (t *Task) CIScenarios() map[string]string {
	out := map[string]string{}
	for i := range t.Scenarios {
		if t.Scenarios[i].Tag != "ci" {
			continue
		}
		if name, ok := ParseCIName(t.Scenarios[i].Text); ok {
			out[t.Scenarios[i].ID] = name
		}
	}
	return out
}

// CICheckOf is the stored CI check of a scenario, or nil. A check stored for
// an older `check:` name of the scenario does not count.
func (t *Task) CICheckOf(id string) *CICheck {
	name, ok := t.CIScenarios()[id]
	if !ok {
		return nil
	}
	for i := range t.CIChecks {
		if t.CIChecks[i].ScenarioID == id && t.CIChecks[i].Name == name {
			return &t.CIChecks[i]
		}
	}
	return nil
}

// LiveCIChecks are the stored CI checks that still match a @ci scenario.
func (t *Task) LiveCIChecks() []CICheck {
	var out []CICheck
	for i := range t.Scenarios { // scenario order: stable results
		if c := t.CICheckOf(t.Scenarios[i].ID); c != nil {
			out = append(out, *c)
		}
	}
	return out
}

// MachineAnswers applies every machine result of the task (the @prod checks
// iamhero ran, the GitHub check runs of @ci scenarios) over the answers.
func (t *Task) MachineAnswers(answers []ScenarioResult) []ScenarioResult {
	checks := t.LiveProdChecks() // not checks left from an edited or removed scenario
	return WithCIChecks(WithMachineChecks(answers, checks), t.LiveCIChecks())
}

// WithCIChecks returns the answers with each @ci scenario's answer replaced
// by the check run's result (ci evidence): GitHub outranks what the agent said.
func WithCIChecks(answers []ScenarioResult, checks []CICheck) []ScenarioResult {
	if len(checks) == 0 {
		return answers
	}
	byID := map[string]bool{}
	for i := range checks {
		byID[checks[i].ScenarioID] = true
	}
	out := make([]ScenarioResult, 0, len(answers)+len(checks))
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
		out = append(out, ScenarioResult{ID: checks[i].ScenarioID, Result: r, EvidenceKind: "ci", Confidence: 100, Evidence: "GitHub check run " + checks[i].Name})
	}
	return out
}

// CheckRunUpdates returns the checks to store for a completed run: one per
// @ci scenario whose check name equals run.Name (exact, case-sensitive).
// A scenario whose stored check is the same or newer than the run is left
// out, so a re-delivery changes nothing and an old run never replaces a
// newer one.
func (t *Task) CheckRunUpdates(run CIRun) []CICheck {
	pass, store := CIConclusion(run.Conclusion)
	if !store {
		return nil
	}
	url := ""
	if strings.HasPrefix(run.URL, ghRunPrefix) {
		url = run.URL
	}
	var out []CICheck
	names := t.CIScenarios()
	for i := range t.Scenarios {
		id := t.Scenarios[i].ID
		if name, ok := names[id]; !ok || name != run.Name {
			continue
		}
		name := run.Name
		next := CICheck{ScenarioID: id, Name: name, Pass: pass, Conclusion: run.Conclusion, URL: url, SHA: run.SHA, AppID: run.AppID, At: run.At, CommitUnix: run.CommitUnix}
		if prev := t.CICheckOf(id); prev != nil && !ciNewer(prev.CommitUnix, prev.At, run.CommitUnix, run.At) {
			continue
		}
		out = append(out, next)
	}
	return out
}
