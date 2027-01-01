package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// reviewAnswered is the id of the review in progress that a verdict answers, ""
// for none. The run that reviews an epic never answers one: its token names the
// subtasks it judges, so whose verdict it is needs no id. Its verdict is one more
// review next to the one in progress, which goes on for its own reviewer, also
// when the run passes the id it read in get_task. The run that reviews a commit
// answers the review it was started for, whatever id it passes.
func (s *Server) reviewAnswered(ctx context.Context, t *taskmodel.Task, reviewID string) (string, error) {
	if tok := tokenhandlers.TokenFromContext(ctx); tok != nil && tok.IsReviewer() {
		return tok.ReviewID, nil
	}
	if tok := tokenhandlers.TokenFromContext(ctx); tok != nil && tok.Role == tokenmodel.KeyTechnicalLead && reviewID == "" {
		return "", errx.Forbidden("a key for the role Technical lead answers a review it was given: pass its review_id")
	}
	return reviewID, s.needReviewID(t, reviewID)
}

// needReviewID refuses a verdict that does not say which review it answers
// while one is in progress: it may belong to an earlier one. Nothing is
// stored, so the reviewer can post it again with its id.
func (s *Server) needReviewID(t *taskmodel.Task, reviewID string) error {
	if s.cfg.Handoffs == nil || reviewID != "" || !t.ReviewHold.ActiveAt(utc.Now()) {
		return nil
	}
	return task.ErrReviewInProgress.Wrap(fmt.Errorf("%s reads %s. Pass the review_id you were given; with no review of your own, use comment_task",
		t.ReviewHold.Holder(), t.ReviewHold.ShortSHA()))
}

// reviewedSHA is the commit that a verdict will be stored for, "" when none.
func reviewedSHA(t *taskmodel.Task, asked *reaction.Request, reviewID string) string {
	if asked != nil {
		return asked.Record.SHA
	}
	if h := t.ReviewHold; h != nil && h.ID.Hex() == strings.TrimSpace(reviewID) {
		return h.SHA
	}
	return ""
}

// endReviewRound ends the review a stored verdict answers and reports whether
// the verdict still counts. A late one, whose review ended or was replaced,
// stays on the task as a record and must change nothing else; note says so.
//
// Only a verdict that ended its review gets the commit of it, and only
// afterwards: a late one must not vouch for any commit. If writing it fails the
// verdict vouches for less, not for more, until the next start_review writes it:
// AnswerReview has kept the commit on the task.
func (s *Server) endReviewRound(ctx context.Context, t *taskmodel.Task, reviewID string, c *taskmodel.Comment) (counts bool, note string) {
	if s.cfg.Handoffs == nil || reviewID == "" {
		return true, ""
	}
	var err error
	if c.Review.Late { // it names no commit
		err = s.cfg.Handoffs.EndReview(ctx, t.ID.Hex(), reviewID)
	} else {
		err = s.cfg.Handoffs.AnswerReview(ctx, t.ID.Hex(), reviewID, c.ID)
	}
	if err == nil {
		if tok := tokenhandlers.TokenFromContext(ctx); tok == nil || !tok.IsReviewer() {
			s.stopReplaced(ctx, t) // somebody else answered for the hosted session
		}
		// The hold in t may be an older one than the review just ended.
		if h := t.ReviewHold; h == nil || h.ID.Hex() != strings.TrimSpace(reviewID) {
			return true, ""
		}
		// The review is over: a caller that hangs up now could not repeat this.
		s.countReview(context.WithoutCancel(ctx), t, t.ReviewHold.StartedAt)
		if c.Review.Late || t.ReviewHold.SHA == "" { // a report has no commit to name
			return true, ""
		}
		if err = s.cfg.Comments.SetReviewSHA(context.WithoutCancel(ctx), c.ID, t.ReviewHold.SHA); err != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("review stored without its commit", zap.String("task", t.Key), zap.Error(err))
			return true, "the commit of the review was not stored"
		}
		return true, ""
	}
	if errors.Is(err, task.ErrReviewNotCurrent) {
		if c.ID.Hex() == strings.TrimSpace(reviewID) {
			current, e := s.cfg.Tasks.GetByKey(ctx, t.Key)
			if e != nil {
				logctx.L(ctx, s.cfg.Logger).Warn("could not verify winning verdict", zap.String("task", t.Key), zap.Error(e))
				return false, "review saved, could not verify the winning verdict"
			}
			if win := current.VerdictCommit; win != nil && win.CommentID == c.ID && win.ReviewID == c.ID {
				return false, "this verdict already ended the review"
			}
		}
		return false, "review saved, the task was not changed: " + err.Error() + s.lateBack(ctx, t, c, t.StartedReviewSHA(strings.TrimSpace(reviewID)))
	}
	logctx.L(ctx, s.cfg.Logger).Warn("review in progress not ended", zap.String("task", t.Key), zap.Error(err))
	return false, "review saved, the task was not changed: " + err.Error()
}
