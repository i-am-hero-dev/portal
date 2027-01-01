package views

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func TestReportCard_PreRead(t *testing.T) {
	t.Parallel()
	card := func(reads []model.PreRead) string {
		var buf bytes.Buffer
		d := BuildReports("6b080f2d710000000000e197", []*model.Comment{{Type: model.CommentReport, Report: &model.Report{State: model.ReportReadyForReview, Summary: "s", PreReads: reads}}}, Reader{})
		require.NoError(t, ReportCard(d).Render(t.Context(), &buf))
		return buf.String()
	}
	html := card([]model.PreRead{{Model: "<b>Fable</b>", Findings: model.PreReadFindings{Should: 2}, Fixed: 1}})
	assert.Contains(t, html, "<h3>pre-read</h3>")
	assert.Contains(t, html, "&lt;b&gt;Fable&lt;/b&gt;, cost not known: 2 should; fixed 1 of 2")
	assert.Contains(t, card([]model.PreRead{}), "<li>none</li>")
	assert.NotContains(t, card(nil), "pre-read")
}

// A newer report does not hide who read the work of the earlier ones.
func TestReportCard_PreReadsOfEarlierReports(t *testing.T) {
	t.Parallel()
	report := func(reads ...model.PreRead) *model.Comment {
		return &model.Comment{Type: model.CommentReport, Report: &model.Report{State: model.ReportReadyForReview, Summary: "s", PreReads: reads}}
	}
	untold := report()
	none := report()
	none.Report.PreReads = []model.PreRead{}
	var buf bytes.Buffer
	d := BuildReports("6b080f2d710000000000e197", []*model.Comment{
		untold, none,
		report(model.PreRead{Model: "<i>Sonnet</i>", Findings: model.PreReadFindings{Nit: 1}}, model.PreRead{Model: "Haiku"}),
		report(model.PreRead{Model: "Fable", Findings: model.PreReadFindings{Blocker: 1}, Fixed: 1}),
	}, Reader{})
	require.NoError(t, ReportCard(d).Render(t.Context(), &buf))
	latest, earlier, ok := strings.Cut(buf.String(), "<details")
	require.True(t, ok)
	assert.Contains(t, latest, "Fable, cost not known: 1 blocker; fixed 1 of 1")
	assert.NotContains(t, latest, "Sonnet")
	assert.NotContains(t, earlier, "Fable")
	assert.Contains(t, earlier, "pre-read: &lt;i&gt;Sonnet&lt;/i&gt;, cost not known: 1 nit; fixed 0 of 1")
	assert.Contains(t, earlier, "pre-read: Haiku, cost not known: nothing found")
	assert.Contains(t, earlier, "pre-read: none")
	assert.Equal(t, 3, strings.Count(earlier, "pre-read: "), "the first report does not say")
}

// The sheet explains each form a line can have, and stays outside the card, which a
// push replaces.
func TestReportCard_HelpSheet(t *testing.T) {
	t.Parallel()
	var card, help bytes.Buffer
	require.NoError(t, ReportCard(ReportsData{Latest: &ReportView{Summary: "s"}}).Render(t.Context(), &card))
	assert.Contains(t, card.String(), `data-dialog-open="help-report"`)
	assert.NotContains(t, card.String(), "<dialog")
	require.NoError(t, reportHelp().Render(t.Context(), &help))
	for _, word := range []string{`id="help-report"`, "blocker", "should", "nit", "nothing found", "cost not known", "none", "No pre-read line", "READY FOR REVIEW", "scenarios", "commits"} {
		assert.Contains(t, help.String(), word)
	}
}
