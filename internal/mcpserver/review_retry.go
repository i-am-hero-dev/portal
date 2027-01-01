package mcpserver

import (
	"context"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// history is what was decided on t: its comments and the verdicts that have none yet.
func (s *Server) history(ctx context.Context, t *taskmodel.Task) ([]*taskmodel.Comment, error) {
	saved, err := reaction.Snapshot(ctx, s.cfg.Reactions, t.ID)
	if err != nil {
		return nil, err
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, err
	}
	return reaction.WithSaved(ctx, saved, t.ID, comments)
}

// storedAnswer is the comment that the asked review q was answered with, when this is the
// same post again after a lost answer. nil: it is new.
func (s *Server) storedAnswer(ctx context.Context, t *taskmodel.Task, q *reaction.Request, submission string) (*taskmodel.Comment, error) {
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, err
	}
	for _, c := range comments {
		if c.ID == q.ID && c.Review != nil && c.Review.Submission == submission {
			return c, nil
		}
	}
	return nil, nil
}

// postedBefore is the comment of the same submission of this session: the answer got lost
// and the reviewer posts again. With a reviewID it is the comment of that review, also when
// its hold is over; without one a verdict on the work under review. nil: it is new.
func (s *Server) postedBefore(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, reviewID, sha string) (*taskmodel.Comment, error) {
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, err
	}
	author := actor.FromContext(ctx, tenant.Get(ctx)).ID
	mine := func(c *taskmodel.Comment) bool {
		return c.Review != nil && c.AuthorID == author && c.Review.Submission == r.Submission
	}
	for _, c := range comments {
		if reviewID != "" && c.ID.Hex() == reviewID && mine(c) {
			return c, nil
		}
	}
	for _, c := range taskmodel.VerdictsNow(comments, sha) {
		if reviewID == "" && mine(c) && c.Review.AskedSHA == sha {
			return c, nil
		}
	}
	return nil, nil
}

// settledBy: the run of q settled its record before, so what follows a verdict may run.
func settledBy(q *reaction.Request) bool {
	a := q.Record.Last()
	return a != nil && a.RunID == q.ID && !q.Record.Stale && q.Record.State != reaction.StateRequested
}
