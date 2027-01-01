package runnercli

import (
	"context"
	"fmt"
	"slices"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
)

// reviewPoster is the hub's review endpoint; an optional interface so test
// hubs need not implement it.
type reviewPoster interface {
	PostReview(ctx context.Context, runID string, rv *proto.RunReview) error
}

// postCheckReview puts a check run's verdict on the task: back when a
// blocking or should-fix finding is open, ok otherwise. A review that
// could not run posts nothing: no verdict is better than a false ok.
func (a *autoRun) postCheckReview(ctx context.Context, verifyWhy string) {
	if len(a.reviews) == 0 || a.reviews[len(a.reviews)-1].Failed {
		return
	}
	hub, ok := a.l.Hub.(reviewPoster)
	if !ok {
		return
	}
	if err := hub.PostReview(ctx, a.r.ID, checkVerdict(a.reviews[len(a.reviews)-1], verifyWhy)); err != nil {
		a.log.Warn("post the review on the task", zap.Error(err))
	}
}

// checkVerdict turns the reviewer's round (and a red verify) into the
// task review the hub stores. Only the reviewer's blocking and
// should-fix findings make it back; the hub makes follow-ups of those that are rare.
func checkVerdict(res ReviewResult, verifyWhy string) *proto.RunReview {
	rv := &proto.RunReview{
		Verdict: "ok", Summary: clip(res.Summary, 300), Rated: true,
		Checked: []string{"code: the task's commits (git show), read by an independent reviewer"},
	}
	if verifyWhy == "" {
		rv.Checked = append(rv.Checked, "the repo's checks on the default branch: green")
	} else {
		// Listed as a nit, not a verdict: main may be red for reasons outside this
		// task, and that must not send every reviewed task back.
		rv.Points = append(rv.Points, proto.RunReviewPoint{Severity: "nit", Likelihood: taskmodel.LikelyNow, Where: "verify on the default branch", What: verifyWhy})
	}
	rv.Checked = append(rv.Checked, res.Checked...)
	sev := map[string]string{sevBlocking: "blocker", sevShouldFix: "should", sevNit: "nit"}
	back := slices.SortedStableFunc(slices.Values(res.Back), worstFirst)
	for _, f := range append(back, res.Nits...) {
		where := f.File
		if f.Line > 0 {
			where = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		// The hub takes at most 500 characters per field; clip leaves room
		// for its ellipsis. The full text stays in review.md.
		rv.Points = append(rv.Points, proto.RunReviewPoint{Severity: sev[f.Severity], Where: clip(where, 499), What: clip(f.Text, 499), Likelihood: f.Likelihood, CoveredBy: f.CoveredBy, Harm: f.Harm})
	}
	if len(res.Back) > 0 {
		rv.Verdict = "back"
	}
	if rv.Summary == "" {
		rv.Summary = "Independent review by the runner (check@v1)."
	}
	if more := len(rv.Points) - maxPoints; more > 0 {
		rv.Points = rv.Points[:maxPoints]
		rv.Summary = fmt.Sprintf("%s (%d more findings are not listed)", clip(rv.Summary, 250), more)
	}
	return rv
}
