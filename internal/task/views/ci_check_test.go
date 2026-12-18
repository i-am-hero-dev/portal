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

// ciTask has one @ci scenario whose check name carries markup and whose run
// URL is a GitHub link, plus a second one with a foreign URL.
func ciTask(url string) (*model.Task, time.Time) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	t := &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "HERO-8", Status: model.StatusReview,
		Scenarios: []model.Scenario{
			{ID: "S1", Tag: "ci", Text: "@ci\nScenario: tests\n  Then green\n  And check: " + payload, UpdatedAt: now},
		},
		CIChecks:    []model.CICheck{{ScenarioID: "S1", Name: payload, Pass: true, Conclusion: "success", URL: url, SHA: "a", At: now}},
		LastAnswers: []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "reasoning", Confidence: 95}},
	}
	return t, now
}

func TestScenarioPage_CILaneShowsRunAndEscapesName(t *testing.T) {
	tk, now := ciTask("https://github.com/o/r/runs/1")
	d := NewScenarioPageData(tk, "", "", now)
	assert.Equal(t, 1, d.Shown, "GitHub's pass is machine evidence: shown")
	html := renderSplit(t, &d)
	assert.Contains(t, html, "GitHub check run")
	assert.Contains(t, html, `href="https://github.com/o/r/runs/1"`)
	assert.Contains(t, html, `rel="noopener noreferrer"`)
	assert.NotContains(t, html, "<img src=x", "the check name is escaped")

	tk, now = ciTask("javascript:alert(1)")
	d = NewScenarioPageData(tk, "", "", now)
	assert.NotContains(t, renderSplit(t, &d), "javascript:", "a stored URL that is not on github.com is not linked")
}

func TestScenarioPage_CIWithoutRunSaysSo(t *testing.T) {
	tk, now := ciTask("")
	tk.CIChecks = nil
	d := NewScenarioPageData(tk, "", "", now)
	assert.Contains(t, renderSplit(t, &d), "no GitHub check run seen yet")
	assert.Equal(t, 0, d.Shown)
}

func TestReportCard_CIChipLinksOnlyToGitHub(t *testing.T) {
	render := func(url string) string {
		tk, _ := ciTask(url)
		d := ReportsData{TaskID: tk.ID.Hex(), Latest: &ReportView{Summary: "done", State: "done", Answers: tk.LastAnswers}}.WithTask(tk)
		var buf bytes.Buffer
		require.NoError(t, ReportCard(d).Render(context.Background(), &buf))
		return buf.String()
	}
	html := render("https://github.com/o/r/runs/1")
	assert.Contains(t, html, "ci: pass")
	assert.Contains(t, html, `href="https://github.com/o/r/runs/1"`)
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, render("https://evil.example/x"), "evil.example")
}

func TestScenarioPage_CISheetShowsCheckAndNoEmptyAgentLane(t *testing.T) {
	tk, now := ciTask("https://github.com/o/r/runs/1")
	tk.LastAnswers = nil
	tk.CIChecks[0].SHA = "0123456789abcdef"
	d := NewScenarioPageData(tk, "S1", "check", now)
	html := renderSplit(t, &d)
	assert.Contains(t, html, "0123456")
	assert.NotContains(t, html, "0123456789")
	assert.Contains(t, html, `href="https://github.com/o/r/runs/1"`)
	assert.NotContains(t, html, "no answer", "no empty agent lane for a @ci scenario")
}

func TestReportCard_DeliveryEvidenceOnlyWhenMergedOrDeployed(t *testing.T) {
	render := func(v *DeliveryView) string {
		d := ReportsData{TaskID: "6b080f2d71dfb3604745e197", Latest: &ReportView{Summary: "done", State: "done"}}.WithDelivery(v)
		var buf bytes.Buffer
		require.NoError(t, ReportCard(d).Render(context.Background(), &buf))
		return buf.String()
	}
	assert.NotContains(t, render(nil), "delivery")
	assert.NotContains(t, render(&DeliveryView{Stage: "branch", Label: "branch"}), "t-blk-delivery")
	html := render(&DeliveryView{Stage: "deployed", Label: "prod", When: "3 hours ago",
		PRs: []DeliveryPR{{Number: 12, Title: "<img src=x onerror=alert(1)>", URL: "https://github.com/o/r/pull/12", State: "merged"}}})
	assert.Contains(t, html, "deployed to prod 3 hours ago")
	assert.Contains(t, html, "merged PR #12")
	assert.Contains(t, html, `href="https://github.com/o/r/pull/12"`)
	assert.NotContains(t, html, "<img src=x")
}
