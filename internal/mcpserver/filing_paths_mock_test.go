package mcpserver_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

func TestFilingPaths(t *testing.T) {
	for _, asked := range []bool{false, true} {
		for _, moved := range []bool{false, true} {
			t.Run(fmt.Sprintf("asked=%t/moved=%t", asked, moved), func(t *testing.T) {
				v := newRVRig(t)
				cover := *v.work
				cover.ID, cover.Key, cover.Status = bson.NewObjectID(), "WORK-9", taskmodel.StatusTodo
				v.cfg.Coverage = func(context.Context, []string) ([]*taskmodel.Task, error) { return []*taskmodel.Task{&cover}, nil }
				f := mocks.NewFollowUps(t)
				v.cfg.FollowUps = f
				onlyNew := mock.MatchedBy(func(ps []taskmodel.ReviewPoint) bool { return len(ps) == 1 && ps[0].What == "new" })
				var args map[string]any
				if asked {
					v.asCodex()
					rec, id := v.rvRecord("both")
					rs := v.asked(rec)
					rs.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(rvAccept(false)).Once()
					rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
					v.leaves(rec, false)
					args = v.verdict(id, "ok")
					args["session_id"] = rvCodex
					f.EXPECT().FileVerdict(mock.Anything, mock.Anything, mock.Anything, rvSHA, onlyNew).Return("WORK-7", nil).Once()
					v.comments.CommentService.EXPECT().SetReviewFollowUpTask(mock.Anything, v.theVerdict(), "WORK-7", mock.Anything).Return(nil).Once()
				} else {
					id := v.held(rvSHA)
					v.answered(id, rvSHA)
					args = v.verdict(id, "ok")
					f.EXPECT().File(mock.MatchedBy(func(ctx context.Context) bool { return taskmodel.FilingID(ctx).Hex() == id }), mock.Anything, rvSHA, onlyNew).Return("WORK-7", nil).Twice()
					v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).Return(nil, errors.New("lost write")).Once()
				}
				stored := v.stores()
				old := rrPoint("should", "old")
				old["covered_by"] = "WORK-9"
				work := rrPoint("should", "new")
				work["likelihood"] = "sometimes"
				follow := []map[string]any{rrNit("typo"), old}
				if moved {
					args["verdict"] = "back"
					args["points"] = []map[string]any{work}
				} else {
					follow = append(follow, work)
				}
				args["follow_ups"] = follow
				v.serve()
				if !asked {
					require.Contains(t, v.refused("review_task", args), "lost write")
				}
				out := v.must("review_task", args)
				require.Contains(t, out, "WORK-7")
				require.Contains(t, out, "WORK-9")
				require.Contains(t, stored.review.CommentMarkdown(), "typo")
			})
		}
	}
}

func TestFilingRetryAfterComment(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	f := mocks.NewFollowUps(t)
	v.cfg.FollowUps = f
	f.EXPECT().File(mock.Anything, mock.Anything, rvSHA, mock.Anything).Return("WORK-7", nil).Once()

	v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).RunAndReturn(func(ctx context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
		require.Equal(t, id, taskmodel.FilingID(ctx).Hex())
		cid := taskmodel.FilingID(ctx)
		require.False(t, cid.IsZero())
		if len(v.said) > 0 {
			return nil, task.ErrCommentExists
		}
		v.stored.id = cid
		c := &taskmodel.Comment{ID: cid, TaskID: v.work.ID, AuthorID: actor.FromContext(ctx, "").ID, Review: r, Type: taskmodel.CommentReview}
		v.said = append(v.said, c)
		return c, nil
	}).Once()
	v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, v.theVerdict()).Return(errors.New("write interrupted")).Once()
	v.answered(id, rvSHA)
	args := v.verdict(id, "ok")
	args["follow_ups"] = rvFinding("should", "new")
	v.serve()
	for range 2 {
		v.must("review_task", args)
	}
	require.Len(t, v.said, 1)
}

func TestFilingRetryRejectsOtherAuthor(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	v.said = append(v.said, &taskmodel.Comment{ID: v.work.ReviewHold.ID, TaskID: v.work.ID, AuthorID: "other", Type: taskmodel.CommentReview, Review: &taskmodel.Review{Verdict: "ok", Summary: "read"}})

	v.serve()
	require.Contains(t, v.refused("review_task", v.verdict(id, "ok")), "another reviewer")
}
