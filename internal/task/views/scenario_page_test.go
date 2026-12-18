package views

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

const payload = `<img src=x onerror=alert(1)>`

// pageTask: a passing @prod, a failing @prod, an agent-claimed @test and an
// unreported @manual - one scenario for each rail. Names and excerpts carry
// markup that must come out escaped.
func pageTask() (*model.Task, time.Time) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	prodText := func(name, url string) string {
		return "@prod\nScenario: " + name + "\n  Then GET " + url + "\n  And expect status 200"
	}
	t := &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "HERO-7", Status: model.StatusReview,
		Scenarios: []model.Scenario{
			{ID: "S1", Tag: "prod", Text: prodText("health is up", "https://x.test/healthz"), AuthorName: "MCP · Claude Code", UpdatedAt: now.Add(-2 * time.Hour)},
			{ID: "S2", Tag: "prod", Text: prodText(payload, "https://x.test/maintenance"), AuthorName: "<script>x</script>", UpdatedAt: now.Add(-2 * time.Hour)},
			{ID: "S3", Tag: "test", Text: "@test\nScenario: refused URL is never fetched\n  Then it is not", AuthorName: "you", UpdatedAt: now},
			{ID: "S4", Tag: "manual", Text: "Scenario: readable on a phone\n  Then it is", AuthorName: "you", UpdatedAt: now},
		},
		ProdChecks: []model.ProdCheck{
			{ScenarioID: "S1", URL: "https://x.test/healthz", Pass: true, Status: 200, Excerpt: `{"status":"ok","n":3,"up":true}`, At: now.Add(-time.Minute)},
			{ScenarioID: "S2", URL: "https://x.test/maintenance", Status: 503, Excerpt: payload + "<script>alert(1)</script>", Reason: "status 503, expected 200", At: now.Add(-time.Minute)},
		},
		LastAnswers: []model.ScenarioResult{{ID: "S3", Result: "pass", EvidenceKind: "reasoning", Confidence: 90, Evidence: "the handler checks the URL\n" + payload}},
		Verdicts:    []model.ScenarioVerdict{{ID: "S1", Verdict: model.VerdictAccepted, By: "you", Note: "<b>ok</b>", At: now}},
		ScenarioHistory: []model.ScenarioChange{
			{ID: "S1", Action: model.ScenarioAdded, After: "x", By: "MCP · Claude Code", At: now.Add(-time.Hour)},
			{ID: "S1", Action: model.ScenarioAcceptedLog, After: "<b>ok</b>", By: "you", At: now},
			{ID: "S2", Action: model.ScenarioAdded, After: "x", By: "you", At: now.Add(-time.Hour)},
		},
	}
	return t, now
}

func renderSplit(t *testing.T, d *ScenarioPageData) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, ScenarioSplit(*d).Render(context.Background(), &buf))
	return buf.String()
}

func TestScenarioPage_RailsSummaryAndSelection(t *testing.T) {
	tk, now := pageTask()
	d := NewScenarioPageData(tk, "", "", now)
	assert.Equal(t, "S1", d.Selected, "no ?s= selects the first scenario")
	assert.Equal(t, []int{1, 1, 1, 1}, []int{d.Shown, d.Claimed, d.Failed, d.NotReported})
	require.NotNil(t, d.Run)
	assert.Equal(t, 1, d.Run.Pass)
	assert.Equal(t, 1, d.Run.Fail)

	html := renderSplit(t, &d)
	for _, rail := range []string{"t-sp-card t-sp-shown t-sp-sel", "t-sp-card t-sp-failed", "t-sp-card t-sp-claimed", "t-sp-card t-sp-none"} {
		assert.Contains(t, html, rail)
	}
	assert.Equal(t, 1, strings.Count(html, `aria-current="true"`), "only the open scenario is current")
	assert.Contains(t, html, `data-scen-id="S1"`)
	assert.Contains(t, html, "claimed, not shown")
	assert.Contains(t, html, "not reported")
	assert.Contains(t, html, "▶ run @prod checks")
	assert.Contains(t, html, `hx-post="/tasks/`+tk.ID.Hex()+`/prod-checks?page=1&amp;s=S1"`)
	assert.Contains(t, html, `/verdict?page=1&amp;s=S1"`, "the judge row stays on the page")
	assert.Contains(t, html, "GET · body · open in the sheet ›")
	assert.NotContains(t, html, "status 200, expected", "the exchange body is not in the centre")
	assert.Contains(t, html, `class="t-fresh"`)
}

func TestScenarioPage_SheetOfTheSelectedScenario(t *testing.T) {
	tk, now := pageTask()
	html := renderSplit(t, pageOf(tk, "S2", "", now))
	assert.Contains(t, html, `data-scen-id="S2"`)
	assert.Contains(t, html, "status 503, expected 200")
	assert.Contains(t, html, "expect status 200")
	assert.Contains(t, html, "✗ missed")
	assert.Contains(t, html, "503 Service Unavailable")
	assert.Contains(t, html, "safe GET · no cookies · no auth")

	// A flat JSON body is laid out as key/value lines.
	ok := renderSplit(t, pageOf(tk, "S1", "", now))
	assert.Contains(t, ok, `<ol class="t-sp-xb`)
	assert.Contains(t, ok, "&#34;ok&#34;")
	assert.Contains(t, ok, "✓ met")
	assert.Contains(t, ok, "body · 31 chars")

	// The other tags show the agent's answer on the CHECK tab.
	claimed := renderSplit(t, pageOf(tk, "S3", "", now))
	assert.Contains(t, claimed, "reasoning · 90% sure")
	none := renderSplit(t, pageOf(tk, "S4", "history", now))
	assert.Contains(t, none, "no answer in the latest report")
	assert.Contains(t, none, `data-scen-tab="history"`)
}

func TestScenarioPage_HistoryIsNewestFirstAndMarksAgents(t *testing.T) {
	tk, now := pageTask()
	d := NewScenarioPageData(tk, "S1", "", now)
	require.NotNil(t, d.Sheet)
	kinds := make([]string, 0, len(d.Sheet.History))
	for _, r := range d.Sheet.History {
		kinds = append(kinds, r.Kind)
	}
	assert.Equal(t, []string{"accepted", "machine", "added"}, kinds)
	assert.True(t, d.Sheet.History[2].Agent, "MCP authors are agents")
	assert.False(t, d.Sheet.History[0].Agent, `"you" is the owner`)
	html := renderSplit(t, &d)
	assert.Contains(t, html, "◆ added · MCP · Claude Code")
	assert.Contains(t, html, "&lt;b&gt;ok&lt;/b&gt;")
}

// Scenario names, authors, evidence, notes and the body excerpt come from
// agents and remote servers: nothing of it may come out as live markup.
func TestScenarioPage_EscapesAgentText(t *testing.T) {
	tk, now := pageTask()
	tk.Scenarios = append(tk.Scenarios, model.Scenario{ID: "S5", Tag: "manual", Text: "Scenario: [x](javascript:alert(1))\n  Then ok", AuthorName: "you", UpdatedAt: now})
	for _, sel := range []string{"S1", "S2", "S3", "S5"} {
		for _, tab := range []string{"", "history", "spec"} {
			html := renderSplit(t, pageOf(tk, sel, tab, now))
			for _, bad := range []string{"<img src=x", "<script>", "<b>ok", `href="javascript`} {
				assert.NotContains(t, html, bad, "%s %s", sel, tab)
			}
		}
	}
	html := renderSplit(t, pageOf(tk, "S2", "", now))
	assert.Contains(t, html, "&lt;img src=x onerror=alert(1)&gt;")
	assert.Contains(t, html, "&lt;script&gt;alert(1)&lt;/script&gt;")
}

func TestScenarioPage_EmptyIsOneLine(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "HERO-8"}
	html := renderSplit(t, pageOf(tk, "S1", "", time.Now()))
	assert.Contains(t, html, "no scenarios yet")
	assert.NotContains(t, html, "t-sp-card")
	assert.NotContains(t, html, "data-scen-sheet")
}

func TestScenarioPanel_LinksToThePage(t *testing.T) {
	tk, _ := pageTask()
	var buf bytes.Buffer
	require.NoError(t, ScenarioPanel(NewScenarioPanelData(tk, nil)).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), `href="/t/HERO-7/scenarios" hx-boost="false"`)
}

func TestFlatJSON(t *testing.T) {
	cases := map[string]bool{
		`{"a":"b","n":1,"t":true,"z":null}`: true,
		`{"a":{"b":1}}`:                     false,
		`{"a":[1]}`:                         false,
		`{"a":"cut`:                         false,
		`[1,2]`:                             false,
		`{"a":1} trailing`:                  false,
		`plain text`:                        false,
		`{}`:                                false,
	}
	for in, want := range cases {
		_, ok := flatJSON(in)
		assert.Equal(t, want, ok, in)
	}
	pairs, _ := flatJSON(`{"z":"1","a":2}`)
	assert.Equal(t, []BodyPair{{"z", `"1"`}, {"a", "2"}}, pairs, "document order is kept")
}

func pageOf(tk *model.Task, sel, tab string, now time.Time) *ScenarioPageData {
	d := NewScenarioPageData(tk, sel, tab, now)
	return &d
}

// HERO-255: the project crumb is two links - the key lists the project's
// tasks, the ▤ glyph opens the project page.
func TestScenarioPage_ProjectCrumbSplit(t *testing.T) {
	tk, now := pageTask()
	d := NewScenarioPageData(tk, "", "", now)
	d.ProjectKey = "HERO"
	html := renderSplit(t, &d)
	pid := tk.ProjectID.Hex()
	assert.Contains(t, html, `href="/all?project=`+pid+`"`)
	assert.Contains(t, html, `href="/projects/`+pid+`" class="t-crumb-prj" hx-boost="false" aria-label="Project page"`)
}

func TestTaskDetail_ProjectCrumbSplit(t *testing.T) {
	var buf bytes.Buffer
	item := TaskItem{ID: bson.NewObjectID().Hex(), ProjectID: bson.NewObjectID().Hex(), Key: "HERO-7", Title: "x"}
	require.NoError(t, TaskDetailPage(item, nil, nil, false).Render(context.Background(), &buf))
	html := buf.String()
	assert.Contains(t, html, `href="/all?project=`+item.ProjectID+`"`)
	assert.Contains(t, html, `href="/projects/`+item.ProjectID+`" class="t-crumb-prj" hx-boost="false" aria-label="Project page"`)
}
