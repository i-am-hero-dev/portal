package views

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

// The card lists every scenario with the latest answer or "not reported";
// evidence is agent text and must come out escaped.
func TestReportCard_ScenarioAnswers(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	img := "6b0ea44c1e0000000000a441"
	comments := []*model.Comment{{
		Type: model.CommentReport, AuthorType: "agent", CreatedAt: now,
		Report: &model.Report{State: model.ReportWorking, Summary: "s", Scenarios: []model.ScenarioResult{
			{ID: "S1", Result: "pass", EvidenceKind: "test", Evidence: "--- PASS: TestA\n<script>alert(1)</script>", Confidence: 90},
			{ID: "S2", Result: "pass", EvidenceKind: "ui", Attachments: []string{img, "../../x"}, Confidence: 70},
		}},
	}}
	scs := []model.Scenario{
		{ID: "S1", Tag: "test", Text: "@test\nScenario: login <b>keeps</b> URL\nThen ok"},
		{ID: "S2", Tag: "ui", Text: "@ui\nScenario: phone\nThen fits"},
		{ID: "S3", Tag: "manual", Text: "Scenario: owner happy\nThen yes"},
	}
	var buf bytes.Buffer
	require.NoError(t, ReportCard(BuildReports("6b080f2d710000000000e197", comments, Reader{}).WithScenarios(scs)).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, "<h3>scenarios</h3>")
	require.Contains(t, html, "login &lt;b&gt;keeps&lt;/b&gt; URL")
	require.NotContains(t, html, "<script>alert")
	require.Contains(t, html, `src="/attachments/`+img+`"`)
	require.NotContains(t, html, "../../x", "a non-id attachment is dropped")
	require.Contains(t, html, "not reported", "S3 was not answered")
	require.Contains(t, html, "test · 90%")
	require.Contains(t, html, "1 of 3 shown with evidence · 1 claimed", "S1 test shown, S2 ui claimed")
	require.Contains(t, html, "score 43/100", "(0.8 + 0.5) / 3")
}

func TestReportCard_FlagsConfidenceWithoutEvidence(t *testing.T) {
	comments := []*model.Comment{{Type: model.CommentReport, Report: &model.Report{State: model.ReportWorking, Summary: "s", Scenarios: []model.ScenarioResult{
		{ID: "S1", Result: "pass", EvidenceKind: "reasoning", Evidence: "read the code", Confidence: 95},
	}}}}
	var buf bytes.Buffer
	d := BuildReports("6b080f2d710000000000e197", comments, Reader{}).WithScenarios([]model.Scenario{{ID: "S1", Tag: "manual", Text: "Scenario: x\nThen y"}})
	require.NoError(t, ReportCard(d).Render(context.Background(), &buf))
	require.Contains(t, buf.String(), "claimed, not shown")
	require.Contains(t, buf.String(), `t-chip t-s-amber" title="scenarios: 0 of 1 shown`)
}

func TestReportCard_NoScenariosNoBlock(t *testing.T) {
	comments := []*model.Comment{{Type: model.CommentReport, Report: &model.Report{State: model.ReportWorking, Summary: "s"}}}
	var buf bytes.Buffer
	require.NoError(t, ReportCard(BuildReports("6b080f2d710000000000e197", comments, Reader{}).WithScenarios(nil)).Render(context.Background(), &buf))
	require.NotContains(t, buf.String(), "scenarios")
}
