package views

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

func ciLine(t *testing.T, r *deliverymodel.CIResult) string {
	t.Helper()
	d := recWith(func(d *deliverymodel.Delivery) {
		d.PRs = []deliverymodel.PR{{Repo: "o/r", Number: 7, State: deliverymodel.PRMerged, HeadSHA: strings.Repeat("b", 40), CI: r}}
	})
	var b strings.Builder
	require.NoError(t, DeliveryFragment("t1", NewDeliveryView(d, "review")).Render(t.Context(), &b))
	return b.String()
}

func TestDeliveryCI(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	red := deliverymodel.CIResult{
		RunID: 1, URL: "https://github.com/o/r/runs/1", StartedAt: at, EndedAt: at.Add(7 * time.Minute), Base: strings.Repeat("a", 40),
		Tested: strings.Repeat("c", 40), Failed: "TestExport <script>", Error: `want "2"`,
	}
	html := ciLine(t, &red)
	for _, want := range []string{"ci failed", "aaaaaaaa..bbbbbbbb · 7m", "TestExport &lt;script&gt;", `href="https://github.com/o/r/runs/1"`, "merge commit cccccccc", `title="want &#34;2&#34;">want &#34;2&#34;</span>`} {
		assert.Contains(t, html, want)
	}
	assert.NotContains(t, html, "<script>")

	bad := red
	bad.URL, bad.Failed, bad.Base = "javascript:alert(1)", "", ""
	html = ciLine(t, &bad)
	assert.NotContains(t, html, "javascript:")
	assert.Contains(t, html, noTestNamed)
	assert.Contains(t, html, ">bbbbbbbb · 7m<", "the run did not say what main was")

	green := red
	green.Passed = true
	html = ciLine(t, &green)
	assert.Contains(t, html, "ci passed")
	assert.NotContains(t, html, "TestExport")

	assert.NotContains(t, ciLine(t, nil), "ci ")
}

// The sheet stays outside the line, which a push replaces.
func TestDeliveryHelp(t *testing.T) {
	html := ciLine(t, nil)
	assert.Contains(t, html, `data-dialog-open="help-delivery"`)
	assert.NotContains(t, html, "<dialog")
	var b strings.Builder
	require.NoError(t, TaskHead(TaskItem{ID: "t1", Key: "DEMO-1"}).Render(t.Context(), &b))
	assert.Equal(t, 1, strings.Count(b.String(), `id="help-delivery"`))
	for _, want := range []string{"ci failed", noTestNamed, "started last", "commit of main", "opens that run", "tries again", "does not decide about the merge"} {
		assert.Contains(t, b.String(), want)
	}
}
