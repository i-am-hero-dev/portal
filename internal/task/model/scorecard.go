// Package model — scorecard.go: the score of a task's latest scenario
// answers (HERO-141), computed by iamhero from the result and the kind of
// evidence. The agent's confidence never enters it; it only raises a flag
// when it is high on weak evidence.
package model

// EvidenceWeights is the one table of evidence weights (DoD HERO-141).
// prod_check is machine evidence (iamhero runs it, HERO-145); test and
// command are text iamhero checks (names, PASS/FAIL, expected text) but the
// agent supplies; ui (screenshots, @ui only) and reasoning need the owner's
// eye; none is nothing.
var EvidenceWeights = map[string]float64{
	"prod_check": 1.0,
	"ci":         1.0, // GitHub's check run (HERO-144), machine evidence like prod_check
	"test":       0.8,
	"command":    0.8,
	"ui":         0.5,
	"reasoning":  0.2,
	"none":       0,
}

// ResultFactors scale the weight by what the answer says happened.
var ResultFactors = map[string]float64{"pass": 1, "partial": 0.5, "fail": 0, "not_run": 0}

// shownKinds are evidence iamhero can check by itself: an answer backed by
// one counts as "shown"; any other pass or partial is only "claimed" until
// the owner accepts it (HERO-142).
var shownKinds = map[string]bool{"prod_check": true, "ci": true, "test": true, "command": true}

// ShownKind reports whether an answer with this evidence kind counts as
// "shown" (iamhero can check it) rather than "claimed" (HERO-239: the agent
// pip of a scenario row is green for shown, amber for claimed).
func ShownKind(kind string) bool { return shownKinds[kind] }

// MismatchConfidence: an agent at least this sure on reasoning or no
// evidence is flagged "claimed, not shown".
const MismatchConfidence = 80

// Scorecard sums up the answers to a task's scenarios.
type Scorecard struct {
	Total   int // scenarios of the task
	Shown   int // pass/partial with checkable evidence, or accepted by the owner
	Claimed int // pass/partial with ui, reasoning or no evidence, not judged yet
	// Rejected are scenarios the owner rejected (they score 0).
	Rejected int
	// Score is 0-100: Σ weight × result factor over all scenarios / Total.
	Score int
	// Mismatch are the scenario ids answered with confidence ≥ 80 on
	// reasoning or no evidence.
	Mismatch []string
}

// ScoreAnswers scores answers against the task's scenarios. Answers and
// verdicts of scenarios the task no longer has are ignored (HERO-252: they
// stay stored, only the score does not see them). Nil when the task has no
// scenarios or no CURRENT scenario has an answer or a verdict (nothing to
// show).
func ScoreAnswers(scenarios []Scenario, answers []ScenarioResult, verdicts ...ScenarioVerdict) *Scorecard {
	current := make(map[string]bool, len(scenarios))
	for i := range scenarios {
		current[scenarios[i].ID] = true
	}
	touched := false
	for i := range answers {
		touched = touched || current[answers[i].ID]
	}
	for i := range verdicts {
		touched = touched || current[verdicts[i].ID]
	}
	if !touched {
		return nil
	}
	judged := make(map[string]string, len(verdicts))
	for i := range verdicts {
		judged[verdicts[i].ID] = verdicts[i].Verdict
	}
	by := make(map[string]*ScenarioResult, len(answers))
	for i := range answers {
		by[answers[i].ID] = &answers[i]
	}
	sc := &Scorecard{Total: len(scenarios)}
	var sum float64
	for i := range scenarios {
		// The owner's verdict wins over the evidence (HERO-142): accepted
		// is shown at full weight, rejected scores nothing.
		switch judged[scenarios[i].ID] {
		case VerdictAccepted:
			sc.Shown++
			sum++
			continue
		case VerdictRejected:
			sc.Rejected++
			continue
		}
		a, ok := by[scenarios[i].ID]
		if !ok {
			continue
		}
		f := ResultFactors[a.Result]
		sum += EvidenceWeights[a.EvidenceKind] * f
		if f > 0 {
			if shownKinds[a.EvidenceKind] {
				sc.Shown++
			} else {
				sc.Claimed++
			}
		}
		// Only a pass or partial can be "claimed, not shown": an honest fail
		// or not_run with high confidence claims nothing (HERO-141).
		if f > 0 && a.Confidence >= MismatchConfidence && (a.EvidenceKind == "reasoning" || a.EvidenceKind == "none") {
			sc.Mismatch = append(sc.Mismatch, a.ID)
		}
	}
	sc.Score = int(sum/float64(sc.Total)*100 + 0.5)
	return sc
}

// UnreportedScenarios are the task's scenarios its latest report does not
// answer (HERO-142). @prod scenarios are left out: iamhero checks those
// itself and the agent may not answer them. A @ci scenario with a stored
// check run is left out too: GitHub's result answers it (HERO-144); with no
// run yet the agent still has to report it.
func (t *Task) UnreportedScenarios() []string {
	answered := make(map[string]bool, len(t.LastAnswers))
	for i := range t.LastAnswers {
		answered[t.LastAnswers[i].ID] = true
	}
	var out []string
	for i := range t.Scenarios {
		if sc := &t.Scenarios[i]; sc.Tag != "prod" && !answered[sc.ID] && t.CICheckOf(sc.ID) == nil {
			out = append(out, sc.ID)
		}
	}
	return out
}
