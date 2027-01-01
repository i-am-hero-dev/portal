package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// A back sends the task to work. One that was closed stays closed, unless its review was
// started after that, and a task that somebody moved while the verdict was saved stays too.
func TestReviewTask_WhereABackLeavesTheTask(t *testing.T) {
	for name, tc := range map[string]struct {
		status      string
		closedAfter bool // closed after the review was started
		movedDuring bool
		moves       bool
	}{
		"in review":                  {taskmodel.StatusReview, false, false, true},
		"closed while it was read":   {taskmodel.StatusCancelled, true, false, false},
		"closed before it was read":  {taskmodel.StatusDone, false, false, true},
		"closed while it was saved ": {taskmodel.StatusReview, false, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			id := r.holds(rrSHA, "")
			r.work.Status = tc.status
			if taskmodel.IsClosed(tc.status) {
				at := utc.Now().Add(-time.Minute)
				if tc.closedAfter {
					at = utc.Now().Add(time.Minute)
				}
				r.work.StatusHistory = []taskmodel.StatusChange{{To: tc.status, ChangedAt: at}}
			}
			r.stores()
			if tc.movedDuring {
				r.handoffs.EXPECT().AnswerReview(mock.Anything, r.work.ID.Hex(), id, mock.Anything).RunAndReturn(func(context.Context, string, string, bson.ObjectID) error {
					r.work.Status = taskmodel.StatusCancelled
					r.work.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusCancelled, ChangedAt: utc.Now()}}
					return nil
				}).Once()
			} else {
				r.ends(id)
			}
			r.namesCommit(rrSHA)
			if tc.moves {
				r.updates(r.work, func(in *task.UpdateInput) bool {
					return *in.Status == taskmodel.StatusInProgress && in.Checkoff == taskmodel.IsClosed(tc.status) && in.SentBackAt == rrSHA
				}, nil)
			}
			out := r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id}, rrPoint("blocker", "wrong")))
			if tc.movedDuring {
				assert.Contains(t, out, `"status":"cancelled"`, "the answer names the status the task is in")
			}
		})
	}
}

// An ok on the commit whose back sent the task to work puts it back in review.
func TestReviewTask_AnOkReplacesTheBack(t *testing.T) {
	for name, unheld := range map[string]bool{"in progress": false, "in todo as nobody held it": true} {
		t.Run(name, func(t *testing.T) { okReplacesTheBack(t, unheld) })
	}
}

func okReplacesTheBack(t *testing.T, unheld bool) {
	r := newRoundRig(t)
	r.work.Status = taskmodel.StatusInProgress
	back := rrBack(rrSHA, "two at once")
	back.AuthorID = r.caller.ID // who sent it back takes the back away
	r.said = []*taskmodel.Comment{back}
	r.work.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedAt: back.CreatedAt, SentBackAt: rrSHA}}
	if unheld {
		r.work.Status = taskmodel.StatusTodo
		r.work.StatusHistory = append(r.work.StatusHistory, taskmodel.StatusChange{
			From: taskmodel.StatusInProgress, To: taskmodel.StatusTodo, Reason: taskmodel.NobodyHoldsIt, ChangedAt: back.CreatedAt,
		})
	}
	id := r.holds(rrSHA, "")
	r.stores()
	r.ends(id)
	r.namesCommit(rrSHA)
	r.work.ReviewHold.Again = "two models settled that the back was wrong"
	r.updates(r.work, func(in *task.UpdateInput) bool { return in.RestoresReview && *in.Status == taskmodel.StatusReview }, nil)
	out := r.serve().must("review_task", rrVerdict("ok", map[string]any{"review_id": id}))
	assert.Contains(t, out, `"status":"review"`)
	assert.Contains(t, out, "this ok replaces the back on the same commit")
}

// Of two verdicts for one review only the one that ended it is about its commit: the late
// one is kept, names no commit and moves nothing.
func TestReviewTask_ALateVerdict(t *testing.T) {
	for verdict, note := range map[string]string{"ok": "the task was not changed", "back": "waits for another ok"} {
		t.Run(verdict, func(t *testing.T) {
			r := newRoundRig(t)
			id := r.holds(rrSHA, "")
			r.stores()
			r.handoffs.EXPECT().AnswerReview(mock.Anything, r.work.ID.Hex(), id, mock.Anything).Return(task.ErrReviewNotCurrent).Once()
			points := []map[string]any{}
			if verdict == "back" {
				points = append(points, rrPoint("blocker", "wrong"))
			}
			out := r.serve().must("review_task", rrVerdict(verdict, map[string]any{"review_id": id}, points...))
			assert.Contains(t, out, note)
			assert.Contains(t, out, `"status":"review"`)
		})
	}
}

// A back of a reviewer whose review is over takes their own earlier ok on that commit back.
func TestReviewTask_ALateBackTakesTheOwnOKBack(t *testing.T) {
	r := newRoundRig(t)
	id := r.holds(rrSHA, "")
	r.said = []*taskmodel.Comment{{ID: bson.NewObjectID(), AuthorID: rrCaller, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: rrSHA}}}
	r.work.StartedReviews = []taskmodel.StartedReview{{ID: r.work.ReviewHold.ID, SHA: rrSHA}}
	r.work.ReviewHold = nil
	r.stores()
	r.handoffs.EXPECT().AnswerReview(mock.Anything, r.work.ID.Hex(), id, mock.Anything).Return(task.ErrReviewNotCurrent).Once()
	r.comments.CommentService.EXPECT().SetReviewTakesBack(mock.Anything, mock.Anything, rrSHA).Return(nil).Once()
	out := r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id}, rrPoint("blocker", "wrong")))
	assert.Contains(t, out, "It takes your ok on "+rrSHA[:8]+" back")
}

// A verdict that counts has the pull request judged again and wakes nothing else.
func TestReviewTask_JudgesThePullRequestAgain(t *testing.T) {
	r := newRoundRig(t)
	merges := mcpmocks.NewMerges(t)
	merges.EXPECT().Task(mock.Anything, r.work.ID).Return(errx.Conflict("github is down")).Once()
	r.stores()
	r.serve(r.merging(merges))
	assert.Contains(t, r.must("review_task", rrVerdict("ok", nil)), "could not be judged again now")
}
