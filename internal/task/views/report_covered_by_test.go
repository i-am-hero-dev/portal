package views

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func TestReportCard_CoveredBy(t *testing.T) {
	t.Parallel()
	report := func(c ...model.CoveredBy) *model.Comment {
		return &model.Comment{Type: model.CommentReport, Report: &model.Report{State: model.ReportReadyForReview, Summary: "s", CoveredBy: c}}
	}
	card := func(c ...*model.Comment) string {
		var buf bytes.Buffer
		require.NoError(t, ReportCard(BuildReports("6b080f2d710000000000e197", c, Reader{})).Render(t.Context(), &buf))
		return buf.String()
	}
	list := []model.CoveredBy{{TaskKey: "DEMO-2", What: "<b>import</b>", Evidence: "<i>commit</i> a1b2c3d"}, {TaskKey: "DEMO-3", What: "export"}}
	latest := card(report(list...))
	earlier := card(report(list...), report())
	_, fold, ok := strings.Cut(earlier, "<details")
	require.True(t, ok)
	assert.Contains(t, latest, "<h3>covered by</h3>")
	assert.NotContains(t, earlier, "<h3>covered by</h3>", "the newest report has none")
	assert.Contains(t, fold, "covered by <a")
	for name, html := range map[string]string{"latest": latest, "earlier": fold} {
		assert.Contains(t, html, `href="/t/DEMO-2"`, name)
		assert.Contains(t, html, "DEMO-2</a>: &lt;b&gt;import&lt;/b&gt;", name)
		assert.Contains(t, html, "evidence: &lt;i&gt;commit&lt;/i&gt; a1b2c3d", name)
		assert.Less(t, strings.Index(html, "DEMO-2"), strings.Index(html, "DEMO-3"), name)
		assert.Equal(t, 1, strings.Count(html, "evidence: "), name)
	}
	assert.NotContains(t, card(report()), "covered by")
}
