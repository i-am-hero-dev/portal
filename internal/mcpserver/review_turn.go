package mcpserver

import (
	"context"
	"strings"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// reviewCall is a verdict of review_task on its way to be stored. judgeAndStore fills
// answered for one that answers an asked review, else stored and stands.
type reviewCall struct {
	t            *taskmodel.Task
	r            *taskmodel.Review
	asked        *reaction.Request
	in           *ReviewIn
	sha          string
	held         bool
	key, unknown string

	answered *CommentOut
	stored   *taskmodel.Comment
	stands   string
}

// judgeAndStore counts the round of the verdict and stores it. It runs in the turn of
// the task, so no other verdict comes in between.
func (s *Server) judgeAndStore(ctx context.Context, c *reviewCall) error {
	t, r, in := c.t, c.r, c.in
	if done, err := s.again(ctx, c); done || err != nil {
		return err
	}
	saved, err := s.prepareReview(ctx, t, r, c.asked, in.ReviewID, c.sha)
	if err != nil {
		return err
	}
	if err = s.countable(ctx, t, c.asked, r, in.ReviewID, byHostedRun(ctx)); err != nil {
		return err
	}
	if err = readCommit(t.Key, in.SHA, askedFor(t, c.asked, c.sha, in.ReviewID), byHostedRun(ctx)); err != nil {
		return err
	}
	commitOnly := false
	if h := t.ReviewHold; c.held {
		r.Again, r.StartedAt, commitOnly = h.Again, h.StartedAt, h.CommitOnly
	}
	if c.unknown, err = s.markReviewer(ctx, t, r, c.key, c.unknown, c.sha); err != nil {
		return err
	}
	if !r.Report.IsZero() && !r.Late && r.Accepts() {
		// Also at the verdict, by the last answer iamhero has: usage of this turn comes later.
		if err = s.independentOnReport(ctx, t, ""); err != nil {
			return err
		}
	}
	if c.asked != nil {
		out, err := s.answerReview(ctx, t, c.asked, r, c.unknown, strings.TrimSpace(in.ReviewID) != "", nil)
		c.answered = &out
		return err
	}
	if c.sha == "" && t.StartedForCommit(strings.TrimSpace(in.ReviewID)) {
		r.SetOver() // its review is over: it names no commit, and says nothing of the task
	}
	if c.stored = saved; c.stored == nil {
		if c.stands, err = s.okStands(ctx, t, r, c.sha, commitOnly); err != nil {
			return err
		}
		if c.stored, err = s.storeReview(ctx, t, r, c.sha, true); err != nil {
			return err
		}
	}
	return storedIdentity(c.stored, c.unknown)
}

// again takes a verdict that is posted a second time, before anything counts it: the
// stored one is the answer, and it is not judged against itself. done: c is filled.
func (s *Server) again(ctx context.Context, c *reviewCall) (done bool, err error) {
	reviewID := strings.TrimSpace(c.in.ReviewID)
	if c.asked != nil {
		have, err := s.storedAnswer(ctx, c.t, c.asked, c.r.Submission)
		if err != nil || have == nil {
			return false, err
		}
		*c.r = *have.Review
		out, err := s.answerReview(ctx, c.t, c.asked, c.r, c.unknown, reviewID != "", have)
		c.answered = &out
		return true, err
	}
	have, err := s.postedBefore(ctx, c.t, c.r, reviewID, c.sha)
	if err != nil || have == nil {
		return false, err
	}
	probe := *c.r
	if c.unknown, err = s.markReviewer(ctx, c.t, &probe, c.key, c.unknown, have.Review.AskedSHA); err != nil {
		return false, err
	}
	*c.r, c.stored = *have.Review, have
	return true, storedIdentity(have, c.unknown)
}
