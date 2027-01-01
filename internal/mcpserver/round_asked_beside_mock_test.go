package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// A back of nits alone from an asked reviewer is refused before the record hears of it: the
// review goes on.
func TestReviewTask_AskedBackOfNitsBesideAnOK(t *testing.T) {
	r := newRoundRig(t)
	r.said = []*taskmodel.Comment{{AuthorID: "tok#codex-1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: rrSHA}}}
	rec := rrAsked("7-100-5")
	r.reactions(rec) // neither accepted nor settled
	args := rrVerdict("back", map[string]any{"review_id": rec.Last().RunID.Hex()}, rrNit("a typo"))
	assert.Contains(t, r.serve().refused("review_task", args), "a back needs a blocker or should point")
	assert.Empty(t, r.stored)
}

// The ok that the round limit asks of a second reviewer settles the record beside the back
// of another one, which leaves it sent back.
func TestReviewTask_AskedLateShouldsLeaveTheBackOfAnother(t *testing.T) {
	r := newRoundRig(t)
	r.said = []*taskmodel.Comment{rrBack(rrSHA, "the empty name")}
	rec := rrAsked("7-100-5")
	id := rec.Last().RunID.Hex()
	m := r.reactions(rec)
	m.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, q *reaction.Request) (*reaction.Request, error) { return q, nil }).Once()
	m.EXPECT().Settle(mock.Anything, answerTo(&rec), mock.MatchedBy(func(v *taskmodel.Review) bool {
		return v.Verdict == taskmodel.ReviewOK && v.LeftBack() && v.Late
	}), r.work.Round()).Return(nil).Once()
	follow := mcpmocks.NewFollowUps(t)
	r.cfg.FollowUps = follow
	follow.EXPECT().FileVerdict(mock.Anything, mock.Anything, mock.Anything, rrSHA, mock.Anything).Return("WORK-2", nil).Once()
	r.comments.CommentService.EXPECT().SetReviewFollowUpTask(mock.Anything, mock.Anything, "WORK-2", mock.Anything).Return(nil).Once()
	r.stores()
	r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()
	later := []map[string]any{rrPoint("should", "a push between two reads")}
	out := r.serve().must("review_task", rrVerdict("ok", map[string]any{"review_id": id, "follow_ups": later}))
	assert.Contains(t, out, `"follow_up_task":"WORK-2"`)
}
