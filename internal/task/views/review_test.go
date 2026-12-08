package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

// Review text is written by agents: none of it may come out as markup.
func TestReviewCard_SeveralReviewsAndNoLiveMarkup(t *testing.T) {
	const xss = `<img src=x onerror=alert(1)><script>alert(1)</script>[x](javascript:alert(1))`
	old := &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev-1", Review: &model.Review{Verdict: model.ReviewBack, Summary: "first round"}}
	newest := &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev-2", Review: &model.Review{
		Verdict: model.ReviewOK, Summary: "ok " + xss,
		Points:  []model.ReviewPoint{{Severity: model.SeverityNit, Where: xss, What: xss, Fix: xss}},
		Checked: []string{xss},
	}}
	plain := &model.Comment{Type: model.CommentReview, Body: "an old plain review"}
	d := BuildReports("t1", []*model.Comment{old, plain, newest})
	require.Len(t, d.Reviews, 2, "plain review comments stay in the timeline only")

	var buf bytes.Buffer
	require.NoError(t, ReportCard(d).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, "rev-2")
	require.Contains(t, html, "1 earlier review (1 back)")
	require.Contains(t, html, "first round")
	require.NotContains(t, html, "<img src=x")
	require.NotContains(t, html, "<script>alert")
	require.NotContains(t, html, `href="javascript:`)
}
