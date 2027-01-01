package mcpserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

var handSHA = strings.Repeat("a1b2c3d4", 5)

// underReview is the hold of a review of WORK-1 that runs now.
func underReview(sha, reviewer string) *taskmodel.ReviewHold {
	now := utc.Now()
	return &taskmodel.ReviewHold{ID: bson.NewObjectID(), SHA: sha, Reviewer: reviewer, StartedAt: now, ExpiresAt: now.Add(time.Hour)}
}

// keepsReview expects one stored verdict that check accepts and returns its comment.
func (r *rig) keepsReview(s *taskmodel.Task, check func(v *taskmodel.Review) bool) *taskmodel.Comment {
	c := &taskmodel.Comment{ID: bson.NewObjectID(), TaskID: s.ID, Type: taskmodel.CommentReview}
	r.comments.CommentService.EXPECT().CreateReview(mock.Anything, s.ID.Hex(), mock.MatchedBy(check)).RunAndReturn(func(_ context.Context, _ string, v *taskmodel.Review) (*taskmodel.Comment, error) {
		c.Review, c.CreatedAt = v, utc.Now()
		return c, nil
	}).Once()
	return c
}

// A second review is refused with the reviewer's name, and the verdict of the first ends it
// and keeps the commit that it is about.
func TestMCP_OneReviewAtATime(t *testing.T) {
	h := newHandRig(t)
	h.work.Status = taskmodel.StatusReview
	start := map[string]any{"task_key": "WORK-1", "sha": strings.Repeat("b", 40), "reviewer": "Opus"}
	hold := underReview(handSHA, "Codex")
	h.hands.EXPECT().StartReview(mock.Anything, h.work.ID.Hex(), mock.MatchedBy(func(in *task.ReviewStartInput) bool {
		return in.SHA == strings.Repeat("b", 40) && in.Reviewer == "Opus"
	})).Return(nil, task.ErrReviewInProgress.Wrap(errors.New("Codex reads a1b2c3d4"))).Once()
	h.work.ReviewHold = hold
	h.serve()

	assert.Contains(t, h.refused("start_review", start), "Codex reads a1b2c3d4")
	assert.Contains(t, h.must("get_task", map[string]any{"task_key": "WORK-1"}), `"review_in_progress"`)

	c := h.keepsReview(h.work, func(v *taskmodel.Review) bool { return v.Verdict == taskmodel.ReviewOK })
	h.hands.EXPECT().AnswerReview(mock.Anything, h.work.ID.Hex(), hold.ID.Hex(), c.ID).Return(nil).Once()
	h.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, c.ID, handSHA).Return(nil).Once()
	h.must("review_task", map[string]any{"task_key": "WORK-1", "review_id": hold.ID.Hex(), "verdict": "ok", "summary": "fine"})
}

// The first review was dropped and a second one started, of another commit or of the same one.
// Whatever the first reviewer still sends, the second goes on and the task keeps its status.
func TestMCP_LateVerdictLeavesTheNewReviewAlone(t *testing.T) {
	for name, secondSHA := range map[string]string{"another commit": strings.Repeat("b", 40), "same commit": handSHA} {
		t.Run(name, func(t *testing.T) {
			h := newHandRig(t)
			h.work.Status = taskmodel.StatusReview
			second := underReview(secondSHA, "Opus")
			first := bson.NewObjectID()
			h.work.ReviewHold = second
			h.work.StartedReviews = []taskmodel.StartedReview{{ID: first, SHA: handSHA}, {ID: second.ID, SHA: secondSHA}}
			late := map[string]any{
				"task_key": "WORK-1", "verdict": "back", "summary": "late verdict",
				"points": []map[string]any{{"likelihood": "now", "severity": "blocker", "what": "seen in the old commit"}},
			}
			h.serve()

			// Nothing is stored of a verdict that names no review.
			assert.Contains(t, h.refused("review_task", late), "review_id")

			late["review_id"] = first.Hex()
			c := h.keepsReview(h.work, func(v *taskmodel.Review) bool { return v.Summary == "late verdict" && v.SHA == "" })
			h.hands.EXPECT().AnswerReview(mock.Anything, h.work.ID.Hex(), first.Hex(), c.ID).Return(task.ErrReviewNotCurrent).Once()
			assert.Contains(t, h.must("review_task", late), "the task was not changed")

			h.hands.EXPECT().EndReview(mock.Anything, h.work.ID.Hex(), first.Hex()).Return(task.ErrReviewNotCurrent).Once()
			h.refused("end_review", map[string]any{"task_key": "WORK-1", "review_id": first.Hex()})

			late["review_id"], late["summary"] = second.ID.Hex(), "own verdict"
			own := h.keepsReview(h.work, func(v *taskmodel.Review) bool { return v.Summary == "own verdict" })
			h.hands.EXPECT().AnswerReview(mock.Anything, h.work.ID.Hex(), second.ID.Hex(), own.ID).Return(nil).Once()
			h.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, own.ID, secondSHA).Return(nil).Once()
			h.updates(h.work, func(in *task.UpdateInput) bool { return in.Status != nil && *in.Status == taskmodel.StatusInProgress },
				func() { h.work.Status = taskmodel.StatusInProgress })
			assert.Contains(t, h.must("review_task", late), `"status":"in_progress"`)
		})
	}
}

var errNotCurrent = task.ErrReviewNotCurrent
