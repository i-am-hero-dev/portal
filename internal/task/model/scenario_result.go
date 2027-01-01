// Package model — scenario_result.go: a report's answer to each acceptance
// scenario of the task (HERO-140).
package model

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// ScenarioResult answers one scenario in a progress report: what happened,
// what kind of evidence backs it, the evidence itself, and how sure the
// agent is. iamhero scores it from the result and the evidence kind, never
// from the confidence (HERO-141).
type ScenarioResult struct {
	ID           string   `bson:"id"                     json:"id"`
	Result       string   `bson:"result"                 json:"result"`       // pass, fail, partial, not_run
	EvidenceKind string   `bson:"evidenceKind"           json:"evidenceKind"` // test, command, prod_check, ci, ui, reasoning, none
	Evidence     string   `bson:"evidence,omitempty"     json:"evidence,omitempty"`
	Link         string   `bson:"link,omitempty"         json:"link,omitempty"` // https
	Attachments  []string `bson:"attachments,omitempty"  json:"attachments,omitempty"`
	Confidence   int      `bson:"confidence"             json:"confidence"` // 0-100
	// ConfidenceSet is false when the agent left confidence out; then
	// Confidence is 0 only by default and calibration must not bucket it.
	ConfidenceSet bool   `bson:"confidenceSet,omitempty" json:"confidenceSet,omitempty"`
	Note          string `bson:"note,omitempty"         json:"note,omitempty"`
	By            string `bson:"by,omitempty"           json:"by,omitempty"` // the reviewer who answered it in a verdict, "" for the author of the report
}

// Scenario result values and evidence kinds.
var (
	ScenarioResults = []string{"pass", "fail", "partial", "not_run"}
	EvidenceKinds   = []string{"test", "command", "prod_check", "ci", "ui", "reasoning", "none"}
)

// Limits of one scenario answer.
const (
	maxEvidenceLen         = 2000
	maxScenarioAttachments = 4
)

// placeholderProofs are "evidence" that proves nothing.
var placeholderProofs = []string{"ok", "done", "works", "passed", "pass", "yes", "verified", "checked", "fine", "it works", "all good", "lgtm"}

// CheckScenarioResults validates a report's answers against the task's
// scenarios. Errors are sentences for the agent. Attachment ids are checked
// by the caller (they must be image attachments of this task).
func CheckScenarioResults(rs []ScenarioResult, scenarios []Scenario) error {
	byID := make(map[string]*Scenario, len(scenarios))
	for i := range scenarios {
		byID[scenarios[i].ID] = &scenarios[i]
	}
	seen := map[string]bool{}
	for i := range rs {
		r := &rs[i]
		r.Evidence, r.Note = strings.TrimSpace(r.Evidence), strings.TrimSpace(r.Note)
		sc, ok := byID[r.ID]
		tag := ""
		if ok {
			tag = sc.Tag
		}
		switch {
		case !ok:
			return fmt.Errorf("scenario %q is not one of this task's scenarios (get_task lists them)", r.ID)
		case seen[r.ID]:
			return fmt.Errorf("scenario %s is answered twice", r.ID)
		case !slices.Contains(ScenarioResults, r.Result):
			return fmt.Errorf("%s: result must be pass, fail, partial or not_run", r.ID)
		case !slices.Contains(EvidenceKinds, r.EvidenceKind):
			return fmt.Errorf("%s: evidence_kind must be test, command, ui, reasoning or none", r.ID)
		case r.Confidence < 0 || r.Confidence > 100:
			return fmt.Errorf("%s: confidence is 0-100", r.ID)
		case len([]rune(r.Evidence)) > maxEvidenceLen || len([]rune(r.Note)) > maxEvidenceLen:
			return fmt.Errorf("%s: evidence and note are max %d characters each", r.ID, maxEvidenceLen)
		case r.EvidenceKind == "ci":
			return fmt.Errorf("%s: evidence_kind ci is written by GitHub check runs, not by agents", r.ID)
		case tag == "prod":
			return fmt.Errorf("%s is a @prod scenario: iamhero runs its check itself, do not answer it", r.ID)
		case r.EvidenceKind == "prod_check":
			// Only iamhero's own run of a @prod check is prod_check evidence
			// (weight 1.0, shown); an agent naming it on another scenario
			// would forge the strongest evidence (HERO-141).
			return fmt.Errorf("%s: evidence_kind prod_check is written by iamhero's own @prod check, not by agents: use test, command, ui, reasoning or none", r.ID)
		}
		seen[r.ID] = true
		if err := checkEvidence(r, tag); err != nil {
			return fmt.Errorf("%s: %w", r.ID, err)
		}
		if err := checkExpected(r, sc); err != nil {
			return fmt.Errorf("%s: %w", r.ID, err)
		}
	}
	return nil
}

// checkEvidence applies the rules that depend on the result, the evidence
// kind and the scenario's tag.
func checkEvidence(r *ScenarioResult, tag string) error {
	if (r.Result == "fail" || r.Result == "not_run") && r.Note == "" {
		return fmt.Errorf("a %s answer needs a note saying why", r.Result)
	}
	if r.Link != "" {
		if u, err := url.Parse(r.Link); err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("link must be an https URL")
		}
	}
	if len(r.Attachments) > maxScenarioAttachments {
		return fmt.Errorf("at most %d attachments", maxScenarioAttachments)
	}
	if len(r.Attachments) > 0 && r.EvidenceKind != "ui" {
		return fmt.Errorf("images are evidence for ui only: paste the %s output as text", r.EvidenceKind)
	}
	if r.EvidenceKind == "ui" && tag != "ui" {
		return fmt.Errorf("evidence_kind ui (screenshots) is for @ui scenarios only")
	}
	if r.Result == "pass" && isPlaceholder(r.Evidence) && len(r.Attachments) == 0 && r.Link == "" {
		return fmt.Errorf("a pass needs real evidence (output, steps or a link), not %q", r.Evidence)
	}
	if (r.EvidenceKind == "test" || r.EvidenceKind == "command") && r.Result != "not_run" && r.Evidence == "" {
		return fmt.Errorf("%s evidence is the real output excerpt as text", r.EvidenceKind)
	}
	if r.EvidenceKind == "ui" && r.Result == "pass" && len(r.Attachments) == 0 {
		return fmt.Errorf("a @ui pass needs at least one screenshot (attachments)")
	}
	return nil
}

func isPlaceholder(s string) bool {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), ".!"))
	return s == "" || slices.Contains(placeholderProofs, s)
}

var (
	testNameRe   = regexp.MustCompile(`(?m)^\s*(?:(?:Given|When|Then|And|But)\s+)?test:\s*(\S.*?)\s*$`)
	expectTextRe = regexp.MustCompile(`(?m)^\s*(?:(?:Given|When|Then|And|But)\s+)?expect: "([^"]+)"\s*$`)
	// failLineRe finds the lines go test prints for a failure: "--- FAIL: TestX",
	// "FAIL<tab>package 0.3s", a bare "FAIL", and "panic:" (a run that died has
	// no FAIL line of its own). It is anchored to the start of a line, so a
	// sentence that mentions the word ("the suite ran with no FAIL lines",
	// "0 FAIL") is not read as a failing result. Line endings are normalised
	// first (hasFailLine), so output pasted with CRLF is read the same.
	failLineRe = regexp.MustCompile(`(?m)^[ \t]*(?:--- FAIL:|panic:|FAIL(?:\t|[ \t]*$))`)
)

// checkExpected: a pass of a @test scenario shows every `test:` name in its
// output and no FAIL line; a pass of a @command scenario shows its
// `expect:` text (the owner's table in HERO-138: iamhero checks the text).
func checkExpected(r *ScenarioResult, sc *Scenario) error {
	if r.Result != "pass" {
		return nil
	}
	switch sc.Tag {
	case "test":
		for _, m := range testNameRe.FindAllStringSubmatch(sc.Text, -1) {
			if !strings.Contains(r.Evidence, m[1]) {
				return fmt.Errorf("the scenario names test %s: its line must be in the pasted output", m[1])
			}
		}
		if hasFailLine(r.Evidence) {
			return fmt.Errorf("the pasted output has a go test failure line (FAIL or panic): that is not a pass")
		}
	case "command":
		for _, m := range expectTextRe.FindAllStringSubmatch(sc.Text, -1) {
			if !strings.Contains(r.Evidence, m[1]) {
				return fmt.Errorf("the scenario expects %q in the output; it is not in the pasted evidence", m[1])
			}
		}
	}
	return nil
}

// hasFailLine reports whether pasted go test output holds a failure line. CRLF
// and lone CR line endings become "\n" first, so "FAIL\r\n" is a bare FAIL line.
func hasFailLine(evidence string) bool {
	evidence = strings.ReplaceAll(strings.ReplaceAll(evidence, "\r\n", "\n"), "\r", "\n")
	return failLineRe.MatchString(evidence)
}
