package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// covers makes WORK-9, an open task beside WORK-1, the one that a finding can name.
func (v *rvRig) covers() {
	cover := *v.work
	cover.ID, cover.Key, cover.Status = bson.NewObjectID(), "WORK-9", taskmodel.StatusTodo
	v.cfg.Coverage = func(context.Context, []string) ([]*taskmodel.Task, error) { return []*taskmodel.Task{&cover}, nil }
}

// An automatic review files after it is settled: only what nobody covers, and nothing when
// a newer commit replaced it.
func TestSettledReview_ACoveredFinding(t *testing.T) {
	for name, settled := range map[string]error{"files the new one": nil, "replaced meanwhile": reaction.ErrReplaced} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			v.covers()
			files := mocks.NewFollowUps(t)
			v.cfg.FollowUps = files
			rec, id := v.rvRecord("both")
			rs := v.asked(rec)
			rs.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(rvAccept(false)).Once()
			settle := rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(settled).Once()
			stored := v.stores()
			v.leaves(rec, settled != nil) // a replaced one ends without a commit
			if settled == nil {
				file := files.EXPECT().FileVerdict(mock.Anything, mock.Anything, mock.MatchedBy(func(id string) bool { return id == stored.id.Hex() }), rvSHA, mock.MatchedBy(func(ps []taskmodel.ReviewPoint) bool {
					return len(ps) == 1 && ps[0].What == "new work"
				})).Return("WORK-7", nil).Once()
				mock.InOrder(settle, file)
				v.comments.CommentService.EXPECT().SetReviewFollowUpTask(mock.Anything, v.theVerdict(), "WORK-7", mock.Anything).Return(nil).Once()
			}

			if settled != nil {
				v.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, v.theVerdict()).Return(nil).Once()
				v.comments.CommentService.EXPECT().SetReviewFollowUpTask(mock.Anything, v.theVerdict(), "", "").Return(nil).Once()
			}

			args := v.verdict(id, "ok")
			args["session_id"] = rvCodex
			args["follow_ups"] = []map[string]any{
				rvTested("should", "tracked already", map[string]any{"covered_by": "WORK-9"}),
				rvTested("should", "new work", nil),
			}
			out := v.serve().must("review_task", args)
			assert.Equal(t, "WORK-9", stored.review.FollowUps[0].Destination)
			if settled == nil {
				assert.Contains(t, out, `{"finding":1,"task_key":"WORK-9","kind":"covered"}`)
				assert.Contains(t, out, `{"finding":2,"task_key":"WORK-7","kind":"filed"}`)
			}
		})
	}
}

// A key that names nothing refuses the verdict before the record accepts it.
func TestSettledReview_ABadCoverageKeyIsRefused(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	v.covers()
	rec, id := v.rvRecord("both")
	v.asked(rec) // no Accept is expected

	args := v.verdict(id, "ok")
	args["session_id"] = rvCodex
	args["follow_ups"] = []map[string]any{rvTested("should", "unknown", map[string]any{"covered_by": "WORK-404"})}
	assert.Contains(t, v.serve().refused("review_task", args), "covered_by must name another task in this project")
}
