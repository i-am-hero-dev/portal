package views

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// ScenarioPanelData is the compact Scenarios block of the task page
// (HERO-139, redone in HERO-239 as docs/mockups/task-scenarios.html part A).
// The numbers come from the Scenarios page builder so the block and the page
// can never disagree; the rows are one line each.
type ScenarioPanelData struct {
	TaskID string
	// Key is the task key; with it the header and the rows link to the
	// Scenarios page (/t/KEY/scenarios).
	Key string
	// Page carries count, summary numbers, the run summary and HasProd.
	Page ScenarioPageData
	Rows []ScenarioMiniRow
	// Epic sums the scenarios of the task's subtasks (part B); nil when no
	// subtask has any.
	Epic *EpicData
	// ToJudge is how many scenarios the owner may still judge (the task is
	// in review or done and the scenario has no verdict); it turns the
	// header link into "judge N ›".
	ToJudge int
	// RunResult is announced to screen readers after "Run @prod checks".
	RunResult string
}

// ScenarioMiniRow is one scenario as a single line of the block.
type ScenarioMiniRow struct {
	ID, Tag, Name string
	// State is the rail: shown, failed, claimed or none.
	State string
	// Fail is the short machine failure ("503 Service Unavailable, ..."), "" when none.
	Fail string
	// Pips are machine, agent and owner evidence, in that order.
	Pips [3]Pip
}

// Pip is one evidence square: Class is g (good), r (bad), a (claimed only)
// or o (nothing yet); Word is the same for screen readers and the tooltip.
type Pip struct{ Class, Word string }

// NewScenarioPanelData builds the block from a task and its subtasks (nil
// when it has none).
func NewScenarioPanelData(t *model.Task, subtasks []*model.Task) ScenarioPanelData {
	now := utc.Now()
	page := NewScenarioPageData(t, "", "", now)
	d := ScenarioPanelData{TaskID: t.ID.Hex(), Key: t.Key, Page: page, Epic: newEpicData(subtasks)}
	for i := range page.Cards {
		d.Rows = append(d.Rows, miniRow(&page.Cards[i]))
		if page.Judge && page.Cards[i].Owner == nil {
			d.ToJudge++
		}
	}
	return d
}

// miniRow reduces a page card to one line: the rail, the name and three pips.
func miniRow(c *ScenarioCard) ScenarioMiniRow {
	r := ScenarioMiniRow{ID: c.ID, Tag: c.Tag, Name: c.Name, State: c.State}
	machine := Pip{"o", "machine: not checked"}
	if m := c.Machine; m != nil && m.Checked {
		if m.Pass {
			machine = Pip{"g", "machine: pass"}
		} else {
			machine = Pip{"r", "machine: fail"}
			r.Fail = m.StatusLabel
			if m.Reason != "" { // no dangling comma when there is no reason
				r.Fail += ", " + m.Reason
			}
			r.Fail = oneLine(strings.TrimSpace(r.Fail), 90)
		}
	}
	agent := Pip{"o", "agent: no answer"}
	if c.Agent != nil && c.Agent.Answer.Reported {
		a := c.Agent.Answer
		switch {
		case a.Result == "fail":
			agent = Pip{"r", "agent: fail"}
		case (a.Result == "pass" || a.Result == "partial") && model.ShownKind(a.Kind):
			agent = Pip{"g", "agent: " + a.Result + " with checkable evidence"}
		case a.Result == "pass" || a.Result == "partial":
			agent = Pip{"a", "agent: " + a.Result + ", claimed only"}
		}
	}
	owner := Pip{"o", "owner: not judged"}
	if o := c.Owner; o != nil {
		if o.Verdict == model.VerdictAccepted {
			owner = Pip{"g", "owner: accepted"}
		} else {
			owner = Pip{"r", "owner: rejected"}
		}
	}
	r.Pips = [3]Pip{machine, agent, owner}
	return r
}

// pipsLabel is the three pips as one sentence (title and aria-label).
func (r *ScenarioMiniRow) pipsLabel() string {
	return r.Pips[0].Word + " · " + r.Pips[1].Word + " · " + r.Pips[2].Word
}

// gherkinLine is one line of a scenario split for highlighting: the leading
// keyword (Scenario:, Given, When, Then, And, But or a @tag) and the rest.
// Both parts are rendered as text by templ (escaped); only the class differs.
type gherkinLine struct {
	Indent, Kw, Rest string
	KwClass          string
}

var gherkinKwRe = regexp.MustCompile(`^(Scenario:|Given|When|Then|And|But|@[a-z]+)(.*)$`)

func gherkinLines(text string) []gherkinLine {
	lines := strings.Split(text, "\n")
	out := make([]gherkinLine, 0, len(lines))
	for _, raw := range lines {
		trimmed := strings.TrimLeft(raw, " \t")
		l := gherkinLine{Indent: raw[:len(raw)-len(trimmed)], Rest: trimmed}
		if m := gherkinKwRe.FindStringSubmatch(trimmed); m != nil {
			l.Kw, l.Rest = m[1], m[2]
			l.KwClass = "t-gk-kw"
			if strings.HasPrefix(m[1], "@") {
				l.KwClass = "t-gk-tag"
			}
		}
		out = append(out, l)
	}
	return out
}

// scenarioTagChip is the chip class of a validation tag: machine-checked
// tags (prod, ci) in teal, the rest neutral.
func scenarioTagChip(tag string) string {
	if tag == "prod" || tag == "ci" {
		return "t-chip t-c-teal"
	}
	return "t-chip t-c-gray"
}

func scenarioWhen(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") }

func scenarioPath(taskID, id string) string { return "/tasks/" + taskID + "/scenarios/" + id }

// verdictChip is the chip class of an owner's verdict.
func verdictChip(v string) string {
	if v == model.VerdictAccepted {
		return "t-chip t-c-green"
	}
	return "t-chip t-s-red"
}

// verdictTitle is the hover text of the owner chip: the note when there is
// one, else the verdict (an empty note must not leave a bare "owner: ").
func verdictTitle(v *ScenarioAnswerView) string {
	if v.VerdictNote == "" {
		return "owner: " + v.Verdict
	}
	return "owner: " + v.VerdictNote
}

func verdictPath(taskID, id string) string { return scenarioPath(taskID, id) + "/verdict" }

// panelCount is the header number: the task's own scenarios, and the ones in
// its subtasks ("14 in 5 subtasks") when there are any.
func panelCount(d *ScenarioPanelData) string {
	switch {
	case d.Epic == nil:
		return fmt.Sprint(d.Page.Count)
	case d.Page.Count == 0:
		return fmt.Sprintf("%d in %s", d.Epic.Sum.Count, plural(d.Epic.Subtasks, "subtask"))
	}
	return fmt.Sprintf("%d + %d in %s", d.Page.Count, d.Epic.Sum.Count, plural(d.Epic.Subtasks, "subtask"))
}

// squareClass is the class of one epic square for a scenario state.
func squareClass(state string) string {
	switch state {
	case "shown":
		return "g"
	case stateFailed:
		return "r"
	case "claimed":
		return "a"
	}
	return ""
}

// withoutLine is the dim footer of the epic part: the subtasks without
// scenarios, at most six keys.
func withoutLine(keys []string) string {
	shown := keys
	more := ""
	if len(keys) > 6 {
		shown, more = keys[:6], fmt.Sprintf(" +%d more", len(keys)-6)
	}
	return plural(len(keys), "subtask") + " without scenarios: " + strings.Join(shown, ", ") + more
}
