package views

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// ScenarioAnswerView is one scenario of the task on the report card: its
// name and tag, and the latest report's answer, or Reported=false.
type ScenarioAnswerView struct {
	ID, Tag, Name string
	Reported      bool
	Result, Kind  string
	Evidence      string
	Link          string
	Images        []string // attachment ids (hex, checked)
	Confidence    int
	Note          string
	// Mismatch: high confidence on reasoning or no evidence (HERO-141).
	Mismatch bool
	// Verdict and VerdictNote: the owner's judgement (HERO-142), "" when none.
	Verdict, VerdictNote string
	// Machine is the check iamhero ran itself on a @prod scenario (HERO-145).
	Machine *model.ProdCheck
	// CI is the GitHub check run of a @ci scenario (HERO-144).
	CI *model.CICheck
}

var scenarioNameRe = regexp.MustCompile(`(?m)^\s*Scenario:\s*(.+?)\s*$`)

// WithScenarios lines the latest report's answers up with the task's
// scenarios (in the task's order). A task without scenarios is unchanged.
func (d ReportsData) WithScenarios(scs []model.Scenario, verdicts ...model.ScenarioVerdict) ReportsData {
	if d.Latest == nil || len(scs) == 0 {
		return d
	}
	answers := map[string]model.ScenarioResult{}
	for i := range d.Latest.Answers {
		answers[d.Latest.Answers[i].ID] = d.Latest.Answers[i]
	}
	for i := range scs {
		sc := &scs[i]
		v := ScenarioAnswerView{ID: sc.ID, Tag: sc.Tag, Name: sc.ID}
		if m := scenarioNameRe.FindStringSubmatch(sc.Text); m != nil {
			v.Name = m[1]
		}
		if a, ok := answers[sc.ID]; ok {
			v.Reported, v.Result, v.Kind, v.Evidence, v.Link, v.Confidence, v.Note = true, a.Result, a.EvidenceKind, a.Evidence, a.Link, a.Confidence, a.Note
			for _, id := range a.Attachments {
				if _, err := bson.ObjectIDFromHex(id); err == nil {
					v.Images = append(v.Images, id)
				}
			}
		}
		for j := range verdicts {
			if verdicts[j].ID == sc.ID {
				v.Verdict, v.VerdictNote = verdicts[j].Verdict, verdicts[j].Note
			}
		}
		d.Latest.Scenarios = append(d.Latest.Scenarios, v)
	}
	d.Latest.Score = model.ScoreAnswers(scs, d.Latest.Answers, verdicts...)
	if d.Latest.Score != nil {
		for i := range d.Latest.Scenarios {
			d.Latest.Scenarios[i].Mismatch = slices.Contains(d.Latest.Score.Mismatch, d.Latest.Scenarios[i].ID)
		}
	}
	return d
}

// ScoreLabel is the scorecard in words: "2/4 shown · 1 claimed · 35".
func ScoreLabel(sc *model.Scorecard) string {
	s := fmt.Sprintf("%d/%d shown", sc.Shown, sc.Total)
	if sc.Claimed > 0 {
		s += fmt.Sprintf(" · %d claimed", sc.Claimed)
	}
	if len(sc.Mismatch) > 0 {
		s += " · unproven" // says why the chip is amber, also where no hover exists
	}
	return s
}

// ScoreLabelLong is the card's wording: "1 of 3 shown with evidence · 1 claimed".
func ScoreLabelLong(sc *model.Scorecard) string {
	s := fmt.Sprintf("%d of %d shown with evidence", sc.Shown, sc.Total)
	if sc.Claimed > 0 {
		s += fmt.Sprintf(" · %d claimed", sc.Claimed)
	}
	if len(sc.Mismatch) > 0 {
		s += " · unproven"
	}
	return s
}

// ScoreTitle explains the chip on hover.
func ScoreTitle(sc *model.Scorecard) string {
	t := fmt.Sprintf("scenarios: %d of %d shown with checked evidence, %d claimed (screenshots or reasoning, until the owner accepts them); score %d of 100 from result × evidence kind", sc.Shown, sc.Total, sc.Claimed, sc.Score)
	if len(sc.Mismatch) > 0 {
		t += "; high confidence without evidence on " + strings.Join(sc.Mismatch, ", ")
	}
	return t
}

// ScoreChipClass: amber when the agent claimed with confidence what it did
// not show, else neutral.
func ScoreChipClass(sc *model.Scorecard) string {
	if len(sc.Mismatch) > 0 {
		return "t-chip t-s-amber"
	}
	return "t-chip t-c-gray"
}

// answerChip is the chip class of a result.
func answerChip(v *ScenarioAnswerView) string {
	switch {
	case !v.Reported:
		return "t-chip t-c-gray"
	case v.Result == "pass":
		return "t-chip t-c-green"
	case v.Result == "fail":
		return "t-chip t-s-red"
	case v.Result == "partial":
		return "t-chip t-s-amber"
	}
	return "t-chip t-c-gray"
}

func answerLabel(v *ScenarioAnswerView) string {
	if !v.Reported {
		return "not reported"
	}
	return strings.ReplaceAll(v.Result, "_", " ")
}

// RejectedLabel is the separate red chip of rejected scenarios ("" = none).
func RejectedLabel(sc *model.Scorecard) string {
	if sc.Rejected == 0 {
		return ""
	}
	return fmt.Sprintf("%d rejected", sc.Rejected)
}
