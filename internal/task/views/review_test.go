package views

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	spendmodel "iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/task/model"
)

// Review text is written by agents: none of it may come out as markup.
func TestReviewCard_SeveralReviewsAndNoLiveMarkup(t *testing.T) {
	const xss = `<img src=x onerror=alert(1)><script>alert(1)</script>[x](javascript:alert(1))`
	old := &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev-1", Review: &model.Review{Verdict: model.ReviewBack, Summary: "first round"}}
	newest := &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev-2", Review: &model.Review{
		Verdict: model.ReviewOK, Summary: "ok " + xss,
		Points:  []model.ReviewPoint{{Severity: model.SeverityNit, Where: xss, What: xss, Fix: xss}},
		Checked: []string{xss}, SHA: "a1b2c3d400112233445566778899aabbccddeeff",
	}}
	plain := &model.Comment{Type: model.CommentReview, Body: "an old plain review"}
	d := BuildReports("t1", []*model.Comment{old, plain, newest}, Reader{})
	require.Len(t, d.Reviews, 2, "plain review comments stay in the timeline only")

	var buf bytes.Buffer
	require.NoError(t, ReportCard(d).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, "rev-2")
	require.Contains(t, html, "1 earlier review (1 back)")
	require.Contains(t, html, "first round")
	require.Contains(t, html, "commit a1b2c3d4</span>", "the reviewed commit, short")
	require.NotContains(t, html, "<img src=x")
	require.NotContains(t, html, "<script>alert")
	require.NotContains(t, html, `href="javascript:`)
}

// The mark stands on every ok of a session iamhero does not know, also a
// folded one, and on no other.
func TestReviewCard_ReviewerNotKnown(t *testing.T) {
	review := func(verdict string, unknown bool) *model.Comment {
		return &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev", Review: &model.Review{Verdict: verdict, Summary: "fine", ReviewerUnknown: unknown}}
	}
	for _, c := range []struct {
		comments []*model.Comment
		marks    int
	}{
		{[]*model.Comment{review(model.ReviewOK, false)}, 0},
		{[]*model.Comment{review(model.ReviewOK, true)}, 1},
		{[]*model.Comment{review(model.ReviewOK, true), review(model.ReviewOK, false)}, 1},
		{[]*model.Comment{review(model.ReviewOK, true), review(model.ReviewOK, true)}, 2},
		{[]*model.Comment{review(model.ReviewBack, true)}, 0}, // a back counts whoever gave it
	} {
		var buf bytes.Buffer
		require.NoError(t, ReportCard(BuildReports("t1", c.comments, Reader{})).Render(context.Background(), &buf))
		require.Equal(t, c.marks, strings.Count(buf.String(), "reviewer not known"))
	}
}

func TestReviewCard_FollowUps(t *testing.T) {
	const xss = `<img src=x onerror=alert(1)>`
	c := func(verdict, key string) *model.Comment {
		return &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev", Review: &model.Review{
			Verdict: verdict, Summary: "read", FollowUpTask: key, FollowUps: []model.ReviewPoint{{Severity: model.SeverityNit, What: "later " + xss}},
		}}
	}
	var buf bytes.Buffer
	require.NoError(t, ReportCard(BuildReports("t1", []*model.Comment{c(model.ReviewBack, "DEMO-5"), c(model.ReviewOK, "DEMO-6")}, Reader{})).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, `href="/t/DEMO-6"`)
	require.Contains(t, html, `href="/t/DEMO-5"`, "also of an earlier review")
	require.Equal(t, 2, strings.Count(html, "later &lt;img"))
	require.NotContains(t, html, "<img src=x")

	buf.Reset()
	require.NoError(t, ReportCard(BuildReports("t1", []*model.Comment{c(model.ReviewOK, "")}, Reader{})).Render(t.Context(), &buf))
	require.Contains(t, buf.String(), "later &lt;img")
	require.NotContains(t, buf.String(), `href="/t/"`)
	require.Contains(t, buf.String(), "stay in this review")
	buf.Reset()
	require.NoError(t, ReportCard(BuildReports("t1", []*model.Comment{{Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewOK, Summary: "read"}}}, Reader{})).Render(context.Background(), &buf))
	require.NotContains(t, buf.String(), "Related follow-up task")
	require.NotContains(t, buf.String(), "These findings stay in this review")
}

func TestReviewCard_Destinations(t *testing.T) {
	r := &model.Review{Verdict: model.ReviewOK, Summary: "read", FollowUpTask: "DEMO-5", FollowUps: []model.ReviewPoint{
		{Severity: "should", What: "existing", Destination: "DEMO-2", CoveredBy: "DEMO-2"},
		{Severity: "should", What: "new", Destination: "DEMO-5", AgainAfter: "DEMO-3"},
	}}
	var buf bytes.Buffer
	require.NoError(t, ReportCard(BuildReports("t1", []*model.Comment{{Type: model.CommentReview, Review: r}}, Reader{})).Render(t.Context(), &buf))
	for _, word := range []string{`href="/t/DEMO-2"`, "covered by", "filed in DEMO-5", "again after DEMO-3"} {
		require.Contains(t, buf.String(), word)
	}
}

// Nothing filed because all is covered: the card must not say the findings stay here.
func TestReviewCard_AllCovered(t *testing.T) {
	r := &model.Review{Verdict: model.ReviewOK, Summary: "read", FollowUps: []model.ReviewPoint{{Severity: "should", What: "existing", Destination: "DEMO-2", CoveredBy: "DEMO-2"}}}
	var buf bytes.Buffer
	require.NoError(t, ReportCard(BuildReports("t1", []*model.Comment{{Type: model.CommentReview, Review: r}}, Reader{})).Render(t.Context(), &buf))
	require.Contains(t, buf.String(), "No new task was filed")
	require.NotContains(t, buf.String(), "stay in this review")
}

func TestReviewCard_Prices(t *testing.T) {
	c := func(author string) *model.Comment {
		return &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorID: author, Review: &model.Review{Verdict: model.ReviewBack, Summary: "read"}}
	}
	d := BuildReports("t1", []*model.Comment{c("k#codex-run-1"), c("k#open"), c("k#codex-run-2")}, Reader{}).WithReviewPrices(map[string]spendmodel.ReviewPrice{"codex-run-1": {USD: 0.431, Floor: true}, "codex-run-2": {USD: 0.004}})
	var buf bytes.Buffer
	require.NoError(t, ReportCard(d).Render(context.Background(), &buf))
	html := buf.String()
	require.Equal(t, 1, strings.Count(html, "review cost ≥ $0.43<"))
	require.Equal(t, 1, strings.Count(html, "review cost &lt;$0.01<"))
	require.Equal(t, 2, strings.Count(html, "API list price of the hosted session"), "none on a review of an open session")
	require.Contains(t, html, "run-changed-t1 from:body", "the price comes after the verdict")
}

// A verdict about a commit of main that no report names counts for its release alone:
// the page says so, and a back on a reported commit has no such mark.
func TestReviewCard_ForTheReleaseAlone(t *testing.T) {
	render := func(r *model.Review) string {
		var buf bytes.Buffer
		d := BuildReports("t1", []*model.Comment{{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev", Review: r}}, Reader{})
		require.NoError(t, ReportCard(d).Render(context.Background(), &buf))
		return buf.String()
	}
	html := render(&model.Review{Verdict: model.ReviewBack, Summary: "x", About: "c0ffee0011223344556677889900aabbccddeeff"})
	require.Contains(t, html, `data-testid="review-for-release"`)
	require.Contains(t, html, "commit c0ffee00 on main alone")
	require.Contains(t, html, "commit c0ffee00</span>", "the commit is shown even without SHA")

	html = render(&model.Review{Verdict: model.ReviewBack, Summary: "x", SHA: "c0ffee0011223344556677889900aabbccddeeff"})
	require.NotContains(t, html, "review-for-release")
}

// A task that is still to be filed is not denied by the card.
func TestReviewCard_FollowUpsNotYetFiled(t *testing.T) {
	points := []model.ReviewPoint{{Severity: model.SeverityShould, What: "later"}}
	c := &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev", Review: &model.Review{
		Verdict: model.ReviewOK, Summary: "read", FollowUps: points, Unfiled: points,
	}}
	var buf bytes.Buffer
	require.NoError(t, ReportCard(BuildReports("t1", []*model.Comment{c}, Reader{})).Render(context.Background(), &buf))
	require.Contains(t, buf.String(), "Findings above a nit will go to a follow-up task.")
	require.NotContains(t, buf.String(), "stay in this review")
}

// Pending nits of an older review are dropped by the sweep, so no task is promised.
func TestReviewCard_PendingNitsStay(t *testing.T) {
	points := []model.ReviewPoint{{Severity: model.SeverityNit, What: "later"}}
	c := &model.Comment{Type: model.CommentReview, AuthorType: "agent", AuthorName: "rev", Review: &model.Review{
		Verdict: model.ReviewOK, Summary: "read", FollowUps: points, Unfiled: points,
	}}
	var buf bytes.Buffer
	require.NoError(t, ReportCard(BuildReports("t1", []*model.Comment{c}, Reader{})).Render(context.Background(), &buf))
	require.Contains(t, buf.String(), "stay in this review")
	require.NotContains(t, buf.String(), "follow-up task.")
}
