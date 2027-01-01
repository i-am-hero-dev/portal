package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// rrAsked is an automatic review of rrSHA that session was asked for.
func rrAsked(session string) reaction.Record {
	return reaction.Record{
		ID: bson.NewObjectID(), Review: tasktier.ReviewCodex, SHA: rrSHA, Repo: "acme/app", State: reaction.StateRequested,
		Holds: tasktier.HoldsBoth, Attempts: []reaction.Attempt{{RunID: bson.NewObjectID(), Session: session, StartedAt: utc.Now()}},
	}
}

// reactions puts the automatic reviews rs of WORK-1 behind the tools.
func (r *rrRig) reactions(rs ...reaction.Record) *mcpmocks.Reactions {
	m := mcpmocks.NewReactions(r.t)
	r.cfg.Reactions = m
	m.EXPECT().Requests(mock.Anything, r.work.ID).Return(rs, nil).Maybe()
	m.EXPECT().ByTask(mock.Anything, r.work.ID).Return(rs, nil).Maybe()
	m.EXPECT().BackStands(mock.Anything, r.work.ID).Return(false, nil).Maybe()
	return m
}

// A verdict that answers an automatic review at another commit than it asked for is refused
// with nothing stored, with the review id or without it; so is a commit with no review.
func TestReviewTask_AVerdictAtAnotherCommitIsRefused(t *testing.T) {
	const session = "7-100-5"
	rec, over := rrAsked(session), rrAsked(session)
	over.Last().Cancelled, over.Last().Problem = true, "somebody ended its review"
	for name, tc := range map[string]struct {
		asked   []reaction.Record
		held    bool
		over    bool
		withID  bool
		refused string
	}{
		"asked by a hand-over":  {asked: []reaction.Record{rec}, withID: true, refused: "asks for the commit " + rrSHA},
		"asked, without the id": {asked: []reaction.Record{rec}, refused: "asks for the commit " + rrSHA},
		"asked with start_review": {
			held: true, withID: true,
			refused: "asks for the commit " + rrSHA,
		},
		"its review is over":             {over: true, withID: true, refused: "asks for the commit " + rrSHA},
		"asked and over, without the id": {asked: []reaction.Record{over}, refused: "pass the review_id"},
		"no review at all":               {refused: "leave sha out"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.reactions(tc.asked...)
			id := rec.Attempts[0].RunID.Hex()
			if tc.held {
				id = r.holds(rrSHA, "")
			}
			if tc.over {
				started := bson.NewObjectID()
				r.work.StartedReviews, id = []taskmodel.StartedReview{{ID: started, SHA: rrSHA}}, started.Hex()
			}
			args := rrVerdict("back", map[string]any{"sha": rrOther}, rrPoint("blocker", "wrong commit"))
			if tc.withID {
				args["review_id"] = id
			}
			got := r.serve().refused("review_task", args)
			assert.Contains(t, got, tc.refused)
			assert.Equal(t, strings.HasPrefix(tc.refused, "asks for"), strings.Contains(got, "Check out"), got)
			assert.Empty(t, r.stored)
		})
	}
}

// The answer to an automatic review is stored for its commit and settled; the task is not
// moved here. One that somebody ended is kept and changes nothing.
func TestReviewTask_AnswersAnAutomaticReview(t *testing.T) {
	const session = "7-100-5"
	for name, tc := range map[string]struct {
		cancelled bool
		settle    error
		note      string
	}{
		"waited for":      {note: "a task in review goes back to in_progress in a moment"},
		"somebody ended":  {cancelled: true, note: "somebody ended this review before its verdict came"},
		"settled by then": {settle: reaction.ErrNotWaiting, note: "nothing else was changed"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			rec := rrAsked(session)
			q := reaction.RequestOf([]reaction.Record{rec}, rec.Attempts[0].RunID.Hex())
			accepted := *q
			accepted.Cancelled = tc.cancelled
			m := r.reactions(rec)
			m.EXPECT().Accept(mock.Anything, mock.Anything).Return(&accepted, nil).Once()
			r.stores()
			id := q.ID.Hex()
			switch {
			case tc.cancelled:
				r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()
			case tc.settle != nil:
				m.EXPECT().Settle(mock.Anything, answerTo(&rec), saysOf("back", rrSHA), r.work.Round()).Return(tc.settle).Once()
				r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()
				r.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, r.theVerdict()).Return(nil).Once()
			default:
				m.EXPECT().Settle(mock.Anything, answerTo(&rec), saysOf("back", rrSHA), r.work.Round()).Return(nil).Once()
				r.ends(id)
				r.namesCommit(rrSHA)
			}
			out := r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id}, rrPoint("blocker", "wrong")))
			assert.Contains(t, out, tc.note)
			require.Len(t, r.stored, 1)
			assert.Equal(t, tc.cancelled, r.stored[0].Foreign)
		})
	}
}

// A verdict tells the automatic reviews of its commit, which wait for it.
func TestReviewTask_WakesTheAutomaticReviews(t *testing.T) {
	r := newRoundRig(t)
	m := r.reactions()
	m.EXPECT().Told(mock.Anything, r.work.ID, rrSHA).RunAndReturn(func(context.Context, bson.ObjectID, string) error { return nil }).Once()
	id := r.holds(rrSHA, "")
	r.stores()
	r.ends(id)
	r.namesCommit(rrSHA)
	r.serve().must("review_task", rrVerdict("ok", map[string]any{"review_id": id}))
}
