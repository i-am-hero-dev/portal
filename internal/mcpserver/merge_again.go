package mcpserver

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// Merges has the open pull requests of a task judged again.
type Merges interface {
	Task(ctx context.Context, taskID bson.ObjectID) error
}

// WithMerges lets a verdict start or stop the merge of the pull request.
func (s *Server) WithMerges(m Merges) { s.merges = m }

// judgeAgain follows a stored verdict that counts: an ok can merge the pull
// request, a back is said on the task as the reason it does not merge. The
// verdict stays when it fails; note tells the reviewer.
func (s *Server) judgeAgain(ctx context.Context, t *taskmodel.Task) (note string) {
	if s.merges == nil {
		return ""
	}
	if err := s.merges.Task(context.WithoutCancel(ctx), t.ID); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("pull request not judged after a verdict", zap.String("task", t.Key), zap.Error(err))
		return "the pull request could not be judged again now: the next check of it, or another verdict, does it"
	}
	return ""
}

// replacedMeanwhile makes a record of a verdict that was stored when a newer commit replaced
// the one it is about, ok or back and whoever gave it. note tells the reviewer.
func (s *Server) replacedMeanwhile(ctx context.Context, t *taskmodel.Task, c *taskmodel.Comment) (note string) {
	note = "review saved, nothing else was changed: a newer commit replaced the one that this review reads, or its pull request conflicts with its base"
	if err := s.cfg.Comments.SetReviewLate(context.WithoutCancel(ctx), c.ID); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("verdict on a replaced commit not marked late", zap.String("task", t.Key), zap.Error(err))
		if c.Review.Verdict == taskmodel.ReviewBack {
			note += backHolds
		}
		return note
	}
	s.judgeAgain(ctx, t) // the back may have been seen before it was marked
	return note
}

// backHolds is what a back does that names no commit and is not marked late.
const backHolds = ". It names no commit: an open pull request that is not merged yet waits for another ok"

// lateBack marks a stored back whose review was over and has the pull request judged
// again. sha is the commit of that review, "" when it is none of the task. Marked as
// late it holds no merge. The back of a reviewer who gave an ok on this commit takes
// that word back: it holds the merge of this commit and of no other. A back of an
// unknown review, or of a session that did not say which it is, is not marked: it
// holds the merge until another ok. One that was set aside is late already. note tells the reviewer what it holds.
func (s *Server) lateBack(ctx context.Context, t *taskmodel.Task, c *taskmodel.Comment, sha string) (note string) {
	if c.Review.Verdict != taskmodel.ReviewBack || c.Review.Foreign {
		return ""
	}
	if sha == "" {
		return backHolds
	}
	of, err := s.whose(ctx, t, sha)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("late review: not known whose commit it is", zap.String("task", t.Key), zap.Error(err))
	}
	foreign := err == nil && !of.own
	if c.Review.ReviewerUnknown && !foreign {
		return backHolds
	}
	all, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	own := slices.ContainsFunc(all, func(o *taskmodel.Comment) bool {
		return o.Review != nil && o.AuthorID == c.AuthorID && o.Review.TakenBackOn(sha)
	})
	switch {
	case err != nil:
	case own && !foreign:
		err = s.cfg.Comments.SetReviewTakesBack(context.WithoutCancel(ctx), c.ID, sha)
		note = ". It takes your ok on " + sha[:min(8, len(sha))] + " back: a pull request that ends there and is not merged yet needs a new commit and an ok on that"
	default:
		err = s.cfg.Comments.SetReviewLate(context.WithoutCancel(ctx), c.ID)
	}
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("late review not marked", zap.String("task", t.Key), zap.Error(err))
		return backHolds
	}
	s.judgeAgain(ctx, t)
	return note
}
