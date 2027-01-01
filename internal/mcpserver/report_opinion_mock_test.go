package mcpserver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

const sameModelWhy = "the reviewer's model (claude-opus-5-6) did the work too, so another model has to review it"

// The author's model gets no hold and no verdict: the rig expects neither to be stored.
func TestReportReview_TheSameModelIsRefused(t *testing.T) {
	v := newRVRig(t)
	report := reportOnly(0)
	v.said = []*taskmodel.Comment{report}
	v.delivery(nil, delivery.Belongs{})
	v.serve(v.opinion(sameModelWhy))
	for _, sid := range []string{"", "other-opus-session"} {
		args := map[string]any{"task_key": "WORK-1", "reviewer": "Opus", "session_id": sid}
		assert.Contains(t, v.refused("start_review", args), "did the work too")
	}
	assert.Contains(t, v.refused("review_task", v.verdict(v.reportHeld(report), "ok")), "did the work too")
}

func TestReportReview_WithoutAJudgeNoSessionReads(t *testing.T) {
	v := newRVRig(t)
	v.said = []*taskmodel.Comment{reportOnly(0)}
	v.delivery(nil, delivery.Belongs{})
	v.serve()
	assert.Contains(t, v.refused("start_review", map[string]any{"task_key": "WORK-1", "reviewer": "Opus"}), "start a hosted review")
}

// iamhero starts the other family itself: Codex for the work of Claude, Claude for that of Codex.
func TestStartReview_AReportGoesToAHostedSessionOfTheOtherFamily(t *testing.T) {
	for reviewer, byCodex := range map[string]bool{"Codex": false, "Claude": true} {
		t.Run(reviewer, func(t *testing.T) {
			v := newRVRig(t)
			report := reportOnly(0)
			v.said = []*taskmodel.Comment{report}
			v.delivery(nil, delivery.Belongs{})
			h := rvHosted(v, byCodex)
			if byCodex {
				h.EXPECT().ReadyClaude(mock.Anything, mock.Anything, "").Return(rvModel, nil).Once()
			} else {
				h.EXPECT().Ready(mock.Anything, mock.Anything, "").Return(nil).Once()
			}
			var started *runner.CommitReviewStart
			h.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *runner.CommitReviewStart) error {
				started = in
				return nil
			}).Once()
			in := v.starts()
			v.must("start_review", map[string]any{"task_key": "WORK-1", "reviewer": reviewer, "brief": "read https://example.com/m"})
			assert.Equal(t, report.ID, in.Report)
			assert.Equal(t, []string{"read https://example.com/m", ""}, []string{started.Brief, started.SHA})
			assert.Equal(t, report.ID, started.Report.ID)
		})
	}
}

// A back returns the work to its author, and the corrected report gets a review of its own.
func TestReportReview_ABackThenACorrectionIsReviewedAgain(t *testing.T) {
	v := newRVRig(t)
	report := reportOnly(0)
	v.said = []*taskmodel.Comment{report}
	v.delivery(nil, delivery.Belongs{})
	id := v.reportHeld(report)
	v.serve(v.opinion(""))
	stored := v.stores()
	v.answeredReport(id)
	v.updates(v.work, func(in *task.UpdateInput) bool { return in.Status != nil && *in.Status == taskmodel.StatusInProgress }, nil)

	v.must("review_task", v.verdict(id, "back"))
	assert.Equal(t, report.ID, stored.review.Report)
	assert.False(t, stored.review.Late)

	corrected := reportOnly(time.Minute)
	v.said = append(v.said, &taskmodel.Comment{Review: stored.review}, corrected)
	v.work.Status, v.work.ReviewHold = taskmodel.StatusReview, nil
	in := v.starts()
	v.must("start_review", map[string]any{"task_key": "WORK-1", "reviewer": "Opus"})
	assert.Equal(t, corrected.ID, in.Report)
}

// A report task is handed over with no_code, and its ok needs no review_id: it is checked too.
func TestReportReview_AnOKWithoutAReviewIDIsOfTheReport(t *testing.T) {
	v := newRVRig(t)
	report := reportOnly(0)
	report.Report.NoCode = true
	v.said = []*taskmodel.Comment{report}
	v.delivery(nil, delivery.Belongs{})
	v.serve(v.opinion(sameModelWhy))
	assert.Contains(t, v.refused("review_task", v.verdict("", "ok")), "did the work too")
}

// The whole cycle for both author families: iamhero starts a reviewer of the other family, its
// back returns the work to its author, and the corrected report goes to such a reviewer again.
func TestReportReview_TheCorrectionCycleOfBothFamilies(t *testing.T) {
	for reviewer, byCodex := range map[string]bool{"Codex": false, "Claude": true} {
		t.Run("reviewed by "+reviewer, func(t *testing.T) {
			v := newRVRig(t)
			report := reportOnly(0)
			v.said = []*taskmodel.Comment{report}
			v.delivery(nil, delivery.Belongs{})
			h := rvHosted(v, byCodex)
			if byCodex {
				h.EXPECT().ReadyClaude(mock.Anything, mock.Anything, "").Return(rvModel, nil).Twice()
			} else {
				h.EXPECT().Ready(mock.Anything, mock.Anything, "").Return(nil).Twice()
			}
			var runs []*runner.CommitReviewStart
			h.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *runner.CommitReviewStart) error {
				runs = append(runs, in)
				return nil
			}).Twice()
			start := func() *task.ReviewStartInput {
				in := v.starts()
				v.must("start_review", map[string]any{"task_key": "WORK-1", "reviewer": reviewer})
				assert.True(t, strings.HasPrefix(in.SessionID, strings.ToLower(reviewer)+"-run-"), in.SessionID)
				return in
			}

			first := start()
			assert.Equal(t, report.ID, first.Report)
			now := utc.Now()
			v.work.ReviewHold = &taskmodel.ReviewHold{ID: first.ID, Report: report.ID, Reviewer: first.Reviewer, StartedAt: now, ExpiresAt: now.Add(time.Hour)}
			stored := v.stores()
			v.answeredReport(first.ID.Hex())
			back := func(in *task.UpdateInput) bool { return in.Status != nil && *in.Status == taskmodel.StatusInProgress }
			v.updates(v.work, back, nil)
			v.must("review_task", v.verdict(first.ID.Hex(), "back"))
			assert.Equal(t, report.ID, stored.review.Report)

			corrected := reportOnly(time.Minute)
			v.said = append(v.said, &taskmodel.Comment{Review: stored.review}, corrected)
			v.work.Status, v.work.ReviewHold = taskmodel.StatusReview, nil
			second := start()
			assert.Equal(t, corrected.ID, second.Report)
			require.Len(t, runs, 2)
			assert.Equal(t, corrected.ID, runs[1].Report.ID)
		})
	}
}
