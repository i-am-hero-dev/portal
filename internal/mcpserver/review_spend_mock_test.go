package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"

	eventmodel "iamhero.dev/internal/agentevent/model"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
)

// counts expects the time of a review of WORK-1 by the Codex session, from its start on.
func (r *rrRig) counts(b *mcpmocks.SessionBinder, started any) {
	b.EXPECT().AddReviewInterval(mock.Anything, "codex-0199-ab", mock.MatchedBy(func(b eventmodel.Binding) bool {
		return b.TaskID == r.work.ID && b.TaskKey == "WORK-1"
	}), started, mock.Anything).Return(nil).Once()
}

// The time of a review by a Codex session is on the task's spend. A reviewer that is no such
// session adds none.
func TestReviewTask_CountsTheTimeOfACodexReviewer(t *testing.T) {
	for name, tc := range map[string]struct {
		session string
		counted bool
	}{"a Codex session": {"0199-ab", true}, "another kind of a session": {"s-codex", false}} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.codexSessions("codex-0199-ab", "s-codex")
			binder := mcpmocks.NewSessionBinder(t)
			r.cfg.SessionBinder = binder
			id := r.holds(rrSHA, "")
			if tc.counted {
				r.counts(binder, r.work.ReviewHold.StartedAt)
			}
			r.stores()
			r.ends(id)
			r.namesCommit(rrSHA)
			r.serve().must("review_task", rrVerdict("ok", map[string]any{"review_id": id, "session_id": tc.session}))
		})
	}
}

// So is that of a review that iamhero asked for, once: a verdict that comes when nobody
// waits for it any more, such as the same one again, adds none.
func TestReviewTask_CountsTheTimeOfAnAskedReview(t *testing.T) {
	for name, settled := range map[string]error{"waited for": nil, "the same verdict again": reaction.ErrNotWaiting} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.codexSessions("codex-0199-ab")
			binder := mcpmocks.NewSessionBinder(t)
			r.cfg.SessionBinder = binder
			rec := rrAsked("codex-0199-ab")
			id := rec.Last().RunID.Hex()
			m := r.reactions(rec)
			m.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, q *reaction.Request) (*reaction.Request, error) { return q, nil }).Once()
			m.EXPECT().Settle(mock.Anything, answerTo(&rec), saysOf("ok", rrSHA), r.work.Round()).Return(settled).Once()
			r.stores()
			if settled == nil {
				r.counts(binder, rec.Last().StartedAt)
				r.ends(id)
				r.namesCommit(rrSHA)
			} else {
				r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()
			}
			r.serve().must("review_task", rrVerdict("ok", map[string]any{"review_id": id, "session_id": "0199-ab"}))
		})
	}
}
