package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func reportOnly(after time.Duration) *taskmodel.Comment {
	return &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: utc.Now().Add(after - time.Hour), Body: "cause found", Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview}}
}

// reportHeld puts a review of the report in progress and returns its id.
func (v *rvRig) reportHeld(report *taskmodel.Comment) string {
	id := v.held("")
	v.work.ReviewHold.Report = report.ID
	return id
}

// opinion lets the server judge who reviews a report: why "" is a second opinion.
func (v *rvRig) opinion(why string) func(*mcpserver.Server) {
	o := mocks.NewReportOpinion(v.t)
	o.EXPECT().OfReport(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(why, nil).Maybe()
	return func(s *mcpserver.Server) { s.WithReportOpinion(o) }
}

// answeredReport expects the end of the review: a report has no commit to store.
func (v *rvRig) answeredReport(id string) {
	v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, v.theVerdict()).Return(nil).Once()
}

func closeRule(v *rvRig, refusal error) *mocks.CloseRule {
	rule := mocks.NewCloseRule(v.t)
	rule.EXPECT().MayCloseUnread(mock.Anything, mock.Anything).Return(refusal).Once()
	independent := v.opinion("")
	v.serve(func(s *mcpserver.Server) { s.WithCloseRule(rule); independent(s) })
	return rule
}

func TestStartReview_AReportNeedsNoCommit(t *testing.T) {
	v := newRVRig(t)
	report := reportOnly(0)
	v.said = []*taskmodel.Comment{report}
	v.delivery(nil, delivery.Belongs{})
	in := v.starts()
	v.serve(v.opinion(""))
	v.must("start_review", map[string]any{"task_key": "WORK-1", "reviewer": "Opus"})
	assert.Equal(t, report.ID, in.Report)
	assert.Empty(t, in.SHA)

	v.said = append(v.said, &taskmodel.Comment{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, Report: report.ID}})
	assert.Contains(t, v.refused("start_review", map[string]any{"task_key": "WORK-1", "reviewer": "Opus"}), "has its verdict")
}

func TestStartReview_ATaskWithACommitNeedsItsSHA(t *testing.T) {
	code := reportOnly(0)
	code.Report.Commits = []taskmodel.CommitRef{{SHA: rvSHA}}
	open := &deliverymodel.Delivery{TaskKey: "WORK-1", PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: deliverymodel.PROpen, Branch: "hero/WORK-1", HeadSHA: rvSHA}}}
	for name, c := range map[string]struct {
		said []*taskmodel.Comment
		rec  *deliverymodel.Delivery
	}{
		"the hand-over names a commit": {said: []*taskmodel.Comment{code}},
		"a pull request is open":       {said: []*taskmodel.Comment{reportOnly(0)}, rec: open},
		"no hand-over":                 {},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.said = c.said
			v.delivery(c.rec, delivery.Belongs{})
			v.serve(func(*mcpserver.Server) {})
			assert.Contains(t, v.refused("start_review", map[string]any{"task_key": "WORK-1", "reviewer": "Opus"}), "sha must be the full commit id")
		})
	}
}

func TestReportReview_AnOKClosesTheTask(t *testing.T) {
	v := newRVRig(t)
	report := reportOnly(0)
	v.said = []*taskmodel.Comment{report}
	v.delivery(nil, delivery.Belongs{})
	id := v.reportHeld(report)
	closeRule(v, nil)
	stored := v.stores()
	v.answeredReport(id)
	var moved *task.UpdateInput
	v.tasks.Service.EXPECT().Update(mock.Anything, v.work.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in *task.UpdateInput) (*taskmodel.Task, error) {
		moved = in
		return v.work, nil
	}).Once()

	out := v.must("review_task", v.verdict(id, "ok"))
	assert.Contains(t, out, "closed: the report has its ok")
	assert.Equal(t, report.ID, stored.review.Report)
	assert.Equal(t, taskmodel.StatusDone, *moved.Status)
}

func TestReportReview_ARefusedCloseKeepsTheOK(t *testing.T) {
	v := newRVRig(t)
	report := reportOnly(0)
	v.said = []*taskmodel.Comment{report}
	v.delivery(nil, delivery.Belongs{})
	id := v.reportHeld(report)
	closeRule(v, errx.Conflict("a question to the owner is open"))
	stored := v.stores()
	v.answeredReport(id)

	assert.Contains(t, v.must("review_task", v.verdict(id, "ok")), "not closed: a question to the owner is open")
	assert.False(t, stored.review.Late)
}

// A verdict on a report that the task does not wait with any more is a record: the rig
// expects no close and no move.
func TestReportReview_ALateVerdictChangesNothing(t *testing.T) {
	old := reportOnly(0)
	open := &deliverymodel.Delivery{TaskKey: "WORK-1", PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: deliverymodel.PROpen, Branch: "hero/WORK-1", HeadSHA: rvSHA}}}
	for name, c := range map[string]struct {
		said []*taskmodel.Comment
		rec  *deliverymodel.Delivery
	}{
		"a newer report":      {said: []*taskmodel.Comment{old, reportOnly(time.Minute)}},
		"a pull request came": {said: []*taskmodel.Comment{old}, rec: open},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.said = c.said
			v.delivery(c.rec, delivery.Belongs{})
			id := v.reportHeld(old)
			v.serve(func(s *mcpserver.Server) { s.WithCloseRule(mocks.NewCloseRule(t)) })
			stored := v.stores()
			v.handoffs.EXPECT().EndReview(mock.Anything, v.work.ID.Hex(), id).Return(nil).Once()

			v.must("review_task", v.verdict(id, "ok"))
			assert.True(t, stored.review.Late)
		})
	}
}

// Two wakes, one report: the hold of the first start refuses the second.
func TestStartReview_AReportTwiceIsOneReview(t *testing.T) {
	v := newRVRig(t)
	report := reportOnly(0)
	v.said = []*taskmodel.Comment{report}
	v.delivery(nil, delivery.Belongs{})
	v.reportHeld(report)
	v.serve(v.opinion(""))
	v.handoffs.EXPECT().StartReview(mock.Anything, v.work.ID.Hex(), mock.Anything).Return(nil, task.ErrReviewInProgress).Once()

	v.refused("start_review", map[string]any{"task_key": "WORK-1", "reviewer": "Opus"})
}

// The first review expired or failed to launch and another one holds the report now.
func TestReportReview_AnOldReviewerChangesNothing(t *testing.T) {
	v := newRVRig(t)
	report := reportOnly(0)
	v.said = []*taskmodel.Comment{report}
	v.delivery(nil, delivery.Belongs{})
	old := bson.NewObjectID()
	v.work.StartedReviews = []taskmodel.StartedReview{{ID: old, Report: report.ID}}
	v.reportHeld(report)
	v.serve(func(s *mcpserver.Server) { s.WithCloseRule(mocks.NewCloseRule(t)) })
	stored := v.stores()

	// The task service leaves the newer hold alone when the old id ends.
	v.handoffs.EXPECT().EndReview(mock.Anything, v.work.ID.Hex(), old.Hex()).Return(nil).Once()

	v.must("review_task", v.verdict(old.Hex(), "ok"))
	assert.True(t, stored.review.Late)
}
