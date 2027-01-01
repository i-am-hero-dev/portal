package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
)

// Somebody ends an automatic review: the request is ended first, then the place is freed and
// the run stopped, also when another review has the place by now. A verdict that was first stays.
func TestEndReview_AnAskedReview(t *testing.T) {
	run := bson.NewObjectID()
	for name, tc := range map[string]struct {
		session string // of the request; "" = no automatic review waited for it
		ending  error  // of Reactions.End
		freeing error  // of Handoffs.EndReview
		stops   bool
		note    bool
		refused string
	}{
		"an open session":            {session: "s-1", note: true},
		"a hosted run":               {session: runnermodel.CommitReviewer(run), stops: true, note: true},
		"a hosted run, no place":     {session: runnermodel.CommitReviewer(run), freeing: task.ErrReviewNotCurrent, stops: true, note: true},
		"the verdict was first":      {ending: reaction.ErrVerdictComes, refused: "being stored right now"},
		"no automatic review":        {},
		"nothing waits, not current": {freeing: task.ErrReviewNotCurrent, refused: task.ErrReviewNotCurrent.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			m, hosted := r.reactions(), mcpmocks.NewHostedReviews(t)
			id := r.holds(rrSHA, "")
			var ended *reaction.Request
			if tc.session != "" {
				ended = &reaction.Request{Record: &reaction.Record{SHA: rrSHA}, ID: r.work.ReviewHold.ID, Session: tc.session}
				m.EXPECT().Told(mock.Anything, r.work.ID, rrSHA).Return(nil).Once()
			}
			m.EXPECT().End(mock.Anything, r.work.ID, id).Return(ended, tc.ending).Once()
			if tc.ending == nil {
				r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(tc.freeing).Once()
			}
			if tc.stops {
				hosted.EXPECT().Stop(mock.Anything, ended.ID, run, mock.Anything).Return(nil).Once()
			}
			r.serve(r.hosted(hosted))
			args := map[string]any{"task_key": "WORK-1", "review_id": id}
			if tc.refused != "" {
				assert.Contains(t, r.refused("end_review", args), tc.refused)
				return
			}
			out := r.must("end_review", args)
			assert.Equal(t, tc.note, strings.Contains(out, "looks for another reviewer"), out)
		})
	}
}
