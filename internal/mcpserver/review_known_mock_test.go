package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
)

// A reviewer that passes the id of its review of another task would post a verdict of no commit.
func TestReview_AnIDThatNamesNoReviewIsRefused(t *testing.T) {
	v := newRVRig(t)
	open := v.held(rvSHA)

	text := v.serve().refused("review_task", v.verdict(bson.NewObjectID().Hex(), "ok"))
	assert.Contains(t, text, "is no review of")
	assert.Contains(t, text, open)
}

// The verdict of a review that another one replaced is still a record.
func TestReview_ALateIDIsStillTaken(t *testing.T) {
	v := newRVRig(t)
	id := rvReplaced(v, rvSHA)
	v.stores()
	v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, mock.Anything).Return(task.ErrReviewNotCurrent).Once()
	v.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, mock.Anything).Return(nil).Maybe()
	v.comments.CommentService.EXPECT().SetReviewTakesBack(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	rvJudged(v, 0)

	assert.Contains(t, v.must("review_task", v.verdict(id, "ok")), "the task was not changed")
}

// A back with nothing that sends the task back is stored as an ok, and is judged as one.
func TestReview_ABackThatIsStoredAsAnOKIsRefusedToo(t *testing.T) {
	v := newRVRig(t)
	v.held(rvSHA)
	args := v.verdict(bson.NewObjectID().Hex(), "back")
	args["points"] = []map[string]any{{"likelihood": "sometimes", "severity": "should", "where": "a.go:1", "what": "a rare one", "reached": "after a restart the page is empty"}}

	text := v.serve().refused("review_task", args)
	assert.Contains(t, text, "your back is stored as an ok")
	assert.Contains(t, text, "is no review of")
}

// The run of an epic review has no id, and its subtasks have open pull requests.
func TestReview_AnEpicRunNeedsNoReviewID(t *testing.T) {
	e := newRVEpic(t)
	deliveries := mocks.NewDeliveries(t)
	rec := &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: deliverymodel.PROpen}}}
	deliveries.EXPECT().Get(mock.Anything, mock.Anything).Return(rec, nil).Maybe()
	e.cfg.Deliveries = deliveries
	e.storesOn(e.subs[0])
	e.serve()
	args := e.verdict("", "ok")
	args["task_key"] = e.subs[0].Key

	e.must("review_task", args)
	assert.NotNil(t, e.stored[e.subs[0].Key])
}
