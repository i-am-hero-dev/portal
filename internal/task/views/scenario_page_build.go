package views

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"iamhero.dev/internal/task/model"
)

// NewScenarioPageData builds the page of a task. selected is the ?s= value
// and tab the ?tab= value; both come from the request, so they are only
// used after matching them against what the task has.
func NewScenarioPageData(t *model.Task, selected, tab string, now time.Time) ScenarioPageData {
	d := ScenarioPageData{
		TaskID: t.ID.Hex(), Key: t.Key, ProjectID: t.ProjectID.Hex(), ProjectKey: projectKeyOf(t.Key),
		Count: len(t.Scenarios), Judge: t.WorkStatus() == model.StatusReview || t.Status == model.StatusDone, InReview: t.WorkStatus() == model.StatusReview,
		Revs:   t.ScenarioRevs(),
		Status: strings.ReplaceAll(t.WorkStatus(), "_", " "),
	}
	prod := t.ProdScenarios()
	d.HasProd = len(prod) > 0
	d.Selected = pickScenario(t.Scenarios, selected)
	var checks []model.ProdCheck
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		c := buildCard(t, sc, now)
		c.Selected = sc.ID == d.Selected
		d.Cards = append(d.Cards, c)
		switch c.State {
		case "shown":
			d.Shown++
		case "claimed":
			d.Claimed++
		case stateFailed:
			d.Failed++
		default:
			d.NotReported++
		}
		if _, ok := prod[sc.ID]; ok {
			if m := t.ProdCheckOf(sc.ID); m != nil {
				checks = append(checks, *m)
			}
		}
	}
	// The same scorecard the report card shows: the machine result replaces
	// the agent's answer for @prod scenarios, the owner's verdict wins.
	if sc := model.ScoreAnswers(t.Scenarios, t.MachineAnswers(t.LastAnswers), t.Verdicts...); sc != nil {
		d.Score, d.HasScore, d.Ticks = sc.Score, true, (sc.Score+5)/10
	}
	for i := range t.Scenarios {
		if t.Scenarios[i].AddedDuringWork && !accepted(t, t.Scenarios[i].ID) {
			d.Waiting++
		}
	}
	d.Run = runSummary(checks, now)
	for i := range t.Scenarios {
		if t.Scenarios[i].ID == d.Selected {
			d.Sheet = buildSheet(t, &t.Scenarios[i], tab, now)
		}
	}
	return d
}

// pickScenario is the requested scenario when the task has it, else the
// first one ("" for a task without scenarios).
func pickScenario(scs []model.Scenario, want string) string {
	for i := range scs {
		if scs[i].ID == want {
			return want
		}
	}
	if len(scs) > 0 {
		return scs[0].ID
	}
	return ""
}

func runSummary(checks []model.ProdCheck, now time.Time) *ProdRunSummary {
	if len(checks) == 0 {
		return nil
	}
	r := &ProdRunSummary{Count: len(checks)}
	var last time.Time
	for i := range checks {
		if checks[i].Pass {
			r.Pass++
		} else {
			r.Fail++
		}
		if checks[i].At.After(last) {
			last = checks[i].At
		}
	}
	r.At = newStamp(last, now)
	return r
}

// scenarioName is the text after "Scenario:", or the id.
func scenarioName(sc *model.Scenario) string {
	if m := scenarioNameRe.FindStringSubmatch(sc.Text); m != nil {
		return m[1]
	}
	return sc.ID
}

// answerOf is the agent's answer to a scenario in the latest report.
func answerOf(t *model.Task, sc *model.Scenario) ScenarioAnswerView {
	v := ScenarioAnswerView{ID: sc.ID, Tag: sc.Tag, Name: scenarioName(sc)}
	for i := range t.LastAnswers {
		a := &t.LastAnswers[i]
		if a.ID != sc.ID {
			continue
		}
		v.Reported, v.Result, v.Kind, v.Evidence, v.Link, v.Confidence, v.Note = true, a.Result, a.EvidenceKind, a.Evidence, a.Link, a.Confidence, a.Note
		v.Images = checkedImages(a.Attachments)
	}
	return v
}

// buildCard lays out one scenario: its rail and the evidence lanes.
func buildCard(t *model.Task, sc *model.Scenario, now time.Time) ScenarioCard {
	c := ScenarioCard{ID: sc.ID, Tag: sc.Tag, Name: scenarioName(sc), Author: sc.AuthorName, Decided: sc.Decided(), Question: sc.Question, DuringWork: sc.AddedDuringWork && !accepted(t, sc.ID), Updated: newStamp(sc.UpdatedAt, now), Lines: gherkinLines(sc.Text)}
	ans := answerOf(t, sc)
	var check *model.ProdCheck
	if sc.Tag == "prod" {
		check = t.ProdCheckOf(sc.ID)
	}
	ci := t.CICheckOf(sc.ID) // nil unless a @ci scenario
	verdict := t.VerdictOf(sc.ID)
	c.State, c.StateLabel = scenarioState(sc, &ans, check, ci, verdict)

	// A @ci scenario waits for GitHub's check run: the machine lane shows it.
	if sc.Tag == "ci" {
		c.Machine = &MachineLane{CI: true}
		if ci != nil {
			c.Machine = &MachineLane{CI: true, Checked: true, Pass: ci.Pass, StatusLabel: "ci: " + ci.Name, Reason: "", URL: CIRunURL(ci), At: newStamp(ci.At, now)}
		}
	}

	if sc.Tag == "prod" {
		c.Machine = &MachineLane{}
		if check != nil {
			c.Machine = &MachineLane{Checked: true, Pass: check.Pass, StatusLabel: httpStatusLabel(check.Status), Reason: check.Reason, At: newStamp(check.At, now)}
		}
	}
	// A @prod or @ci scenario the agent did not answer needs no empty agent
	// lane: iamhero or GitHub checks it itself.
	if ans.Reported || (sc.Tag != "prod" && sc.Tag != "ci") {
		q := oneLine(ans.Evidence, 140)
		c.Agent = &AgentLane{Answer: ans, Quote: q, Cut: q != strings.TrimSpace(ans.Evidence), Ticks: ans.Confidence / 10}
	}
	if verdict != nil {
		c.Owner = &OwnerLane{Verdict: verdict.Verdict, By: verdict.By, Note: verdict.Note, At: newStamp(verdict.At, now)}
	}
	return c
}

// scenarioState is the rail of one scenario. It asks model.ScoreAnswers
// about this scenario alone, so the rules (owner's verdict first, then the
// machine result, then what the agent said with which evidence) exist only
// there.
func scenarioState(sc *model.Scenario, ans *ScenarioAnswerView, check *model.ProdCheck, ci *model.CICheck, verdict *model.ScenarioVerdict) (state, label string) {
	var answers []model.ScenarioResult
	if ans.Reported {
		answers = append(answers, model.ScenarioResult{ID: sc.ID, Result: ans.Result, EvidenceKind: ans.Kind, Confidence: ans.Confidence})
	}
	if check != nil {
		answers = model.WithMachineChecks(answers, []model.ProdCheck{*check})
	}
	if ci != nil {
		answers = model.WithCIChecks(answers, []model.CICheck{*ci})
	}
	var verdicts []model.ScenarioVerdict
	if verdict != nil {
		verdicts = append(verdicts, *verdict)
	}
	score := model.ScoreAnswers([]model.Scenario{*sc}, answers, verdicts...)
	switch {
	case score == nil:
		return "none", "not reported"
	case score.Rejected > 0:
		return "failed", "✗ rejected"
	case score.Shown > 0:
		return "shown", "✓ shown"
	case score.Claimed > 0:
		return "claimed", "claimed, not shown"
	}
	for i := range answers {
		if answers[i].Result == "fail" {
			return "failed", "✗ failed"
		}
	}
	return "none", "not reported"
}

// httpStatusLabel is "200 OK", or "no response" when the request failed.
func httpStatusLabel(status int) string {
	if status == 0 {
		return "no response"
	}
	return fmt.Sprintf("%d %s", status, http.StatusText(status))
}

// oneLine is s on a single line, cut to n runes.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// agentAuthor: scenario history keeps "you" for the owner and the agent's
// own name for MCP clients (service.whoName), so any other name is an agent.
func agentAuthor(by string) bool { return by != "" && by != "you" }

// accepted: the owner accepted scenario id's answer. A scenario the working
// session added itself counts in the score only from then on.
func accepted(t *model.Task, id string) bool {
	v := t.VerdictOf(id)
	return v != nil && v.Verdict == model.VerdictAccepted
}
