package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func renderPanel(t *testing.T, d *ScenarioPanelData) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, ScenarioPanel(*d).Render(context.Background(), &buf))
	return buf.String()
}

// Scenario names, checks, answers, subtask titles and keys are agent-written:
// no live markup comes out of the block.
func TestScenarioPanel_EscapesAgentText(t *testing.T) {
	tk, now := pageTask()
	sub := &model.Task{ID: bson.NewObjectID(), Key: "HERO-8", Title: payload, Scenarios: []model.Scenario{
		{ID: "S1", Tag: "manual", Text: "Scenario: " + payload + "\n  Then it is", UpdatedAt: now}}}
	html := renderPanel(t, ptr(NewScenarioPanelData(tk, []*model.Task{sub})))
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>")
	assert.NotContains(t, html, `href="javascript`)
	assert.Contains(t, html, "&lt;img src=x")
}

func TestScenarioPanel_EmptyIsTheHeaderRow(t *testing.T) {
	html := renderPanel(t, &ScenarioPanelData{TaskID: "6b080f2d71dfb3604745e197"})
	assert.Contains(t, html, "+ SCENARIO")
	assert.NotContains(t, html, "t-blk-list")
	assert.NotContains(t, html, "t-sp-sum")
	assert.NotContains(t, html, "open ›")
}

// One line per scenario, rail from the state, three pips, a link into the
// page with the scenario selected; the summary and run strips are the page's.
func TestScenarioPanel_RowsPipsAndStrips(t *testing.T) {
	tk, _ := pageTask()
	d := NewScenarioPanelData(tk, nil)
	require.Len(t, d.Rows, 4)
	assert.Equal(t, [3]Pip{{"g", "machine: pass"}, {"o", "agent: no answer"}, {"g", "owner: accepted"}}, d.Rows[0].Pips)
	assert.Equal(t, "machine: fail", d.Rows[1].Pips[0].Word)
	assert.Contains(t, d.Rows[1].Fail, "503")
	assert.Equal(t, Pip{"a", "agent: pass, claimed only"}, d.Rows[2].Pips[1])
	assert.Equal(t, [3]Pip{{"o", "machine: not checked"}, {"o", "agent: no answer"}, {"o", "owner: not judged"}}, d.Rows[3].Pips)

	html := renderPanel(t, &d)
	for _, want := range []string{
		`href="/t/HERO-7/scenarios?s=S2" hx-boost="false"`, "t-blk-failed", "t-blk-shown", "t-blk-claimed",
		"t-sp-sum", `class="t-sp-run t-scen-run"`, `hx-post="/tasks/` + d.TaskID + `/prod-checks"`, `hx-target="#task-scenarios"`,
		"fresh-refresh", `data-fresh-target="#task-scenarios"`, "last run",
	} {
		assert.Contains(t, html, want)
	}
	assert.NotContains(t, html, "/verdict", "judging lives on the page")
	assert.NotContains(t, html, "hx-delete", "removing lives on the page")
}

// In review the header link says how many scenarios wait for a verdict;
// before review it is the plain "open ›" (HERO-142).
func TestScenarioPanel_HeaderLinkSaysJudge(t *testing.T) {
	tk, _ := pageTask() // in review, S1 judged
	d := NewScenarioPanelData(tk, nil)
	assert.Equal(t, 3, d.ToJudge)
	assert.Contains(t, renderPanel(t, &d), `judge 3 ›`)
	assert.Contains(t, renderPanel(t, &d), `href="/t/HERO-7/scenarios" hx-boost="false"`)

	tk.Status = model.StatusInProgress
	html := renderPanel(t, ptr(NewScenarioPanelData(tk, nil)))
	assert.Contains(t, html, "open ›")
	assert.NotContains(t, html, "judge ")
}

func TestScenarioPanel_NoProdNoRunStrip(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "HERO-9", Scenarios: []model.Scenario{{ID: "S1", Tag: "manual", Text: "Scenario: a\n  Then b"}}}
	html := renderPanel(t, ptr(NewScenarioPanelData(tk, nil)))
	assert.NotContains(t, html, "t-sp-run")
	assert.Contains(t, html, "t-blk-row")
}

// Part B: subtasks' scenarios are summed; one row per subtask that has any,
// the rail is its worst scenario, the rest is one dim line.
func TestScenarioPanel_EpicSumsSubtasks(t *testing.T) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	mk := func(key string, n int, answers []model.ScenarioResult, verdicts []model.ScenarioVerdict) *model.Task {
		tk := &model.Task{ID: bson.NewObjectID(), Key: key, Title: "title of " + key, LastAnswers: answers, Verdicts: verdicts}
		for i := 1; i <= n; i++ {
			tk.Scenarios = append(tk.Scenarios, model.Scenario{ID: "S" + string(rune('0'+i)), Tag: "test", Text: "Scenario: x\n  Then y", UpdatedAt: now})
		}
		return tk
	}
	ok := model.ScenarioResult{ID: "S1", Result: "pass", EvidenceKind: "test", Confidence: 90}
	subs := []*model.Task{
		mk("HERO-11", 2, []model.ScenarioResult{ok, {ID: "S2", Result: "pass", EvidenceKind: "test"}}, nil),
		mk("HERO-12", 3, []model.ScenarioResult{ok, {ID: "S2", Result: "fail", EvidenceKind: "test"}}, nil),
		mk("HERO-13", 0, nil, nil),
		mk("HERO-14", 2, []model.ScenarioResult{ok}, nil),
	}
	parent := &model.Task{ID: bson.NewObjectID(), Key: "HERO-10"}
	d := NewScenarioPanelData(parent, subs)
	require.NotNil(t, d.Epic)
	assert.Equal(t, "7 in 3 subtasks", panelCount(&d))
	assert.Equal(t, 4, d.Epic.Sum.Shown)
	assert.Equal(t, 1, d.Epic.Sum.Failed)
	assert.Equal(t, 2, d.Epic.Sum.NotReported)
	require.Len(t, d.Epic.Rows, 3)
	assert.Equal(t, []string{"shown", "shown"}, d.Epic.Rows[0].Squares)
	assert.Equal(t, "shown", d.Epic.Rows[0].Rail)
	assert.Equal(t, "failed", d.Epic.Rows[1].Rail)
	assert.Equal(t, "1 fail", d.Epic.Rows[1].CountLabel)
	assert.Equal(t, "claimed", d.Epic.Rows[2].Rail, "one shown, one not reported: not done yet")
	assert.Equal(t, "1/2", d.Epic.Rows[2].CountLabel)

	html := renderPanel(t, &d)
	assert.Contains(t, html, `href="/t/HERO-12/scenarios" hx-boost="false"`)
	assert.Contains(t, html, "1 subtask without scenarios: HERO-13")
	assert.Contains(t, html, "t-sp-sum", "no scenarios of its own: the strip shows the sum")
	assert.NotContains(t, html, "t-sp-run", "no run strip without own @prod scenarios")
	assert.NotContains(t, html, "open ›", "no page of its own to open")
}

func TestScenarioPanel_OwnAndSubtasksTogether(t *testing.T) {
	tk, now := pageTask()
	sub := &model.Task{ID: bson.NewObjectID(), Key: "HERO-8", Title: "sub", Scenarios: []model.Scenario{{ID: "S1", Tag: "manual", Text: "Scenario: a\n  Then b", UpdatedAt: now}}}
	d := NewScenarioPanelData(tk, []*model.Task{sub})
	assert.Equal(t, "4 + 1 in 1 subtask", panelCount(&d))
	html := renderPanel(t, &d)
	assert.Contains(t, html, "t-blk-grp")
	assert.Equal(t, 1, bytes.Count([]byte(html), []byte("t-sp-sum")), "the strip is the task's own")
}

func TestScenarioPanel_SubtasksWithoutScenariosAddNothing(t *testing.T) {
	d := NewScenarioPanelData(&model.Task{ID: bson.NewObjectID(), Key: "HERO-1"}, []*model.Task{{Key: "HERO-2"}})
	assert.Nil(t, d.Epic)
	assert.NotContains(t, renderPanel(t, &d), "without scenarios")
}

func ptr[T any](v T) *T { return &v }
