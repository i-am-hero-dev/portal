package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	"iamhero.dev/pkg/logctx"
)

// RoundOf is the number that a review of the task would have now, 0 when the review
// is no round of the task. reactionID is the record of an automatic review; without one it
// is about the commit that was reported last.
type RoundOf func(ctx context.Context, taskID, reactionID bson.ObjectID) (int, error)

// SetRounds tells the reviewer of a checker which review round of the task it is in.
func (s *Runs) SetRounds(f RoundOf) { s.rounds = f }

// roundOf is the round for the prompt of the checker r, 0 when r is none or it is not known.
// It is only told: what counts is the number when the verdict comes, so a count that
// fails stops no review.
func (s *Runs) roundOf(ctx context.Context, r *model.Run) int {
	var reactionID bson.ObjectID
	switch {
	case s.rounds == nil:
		return 0
	case r.Review != nil:
		reactionID = r.Review.Reaction
	case r.Mode != model.ModeAuto || model.PipelineOf(r) != tags.ReadOnlyPipeline:
		return 0
	}
	n, err := s.rounds(ctx, r.TaskID, reactionID)
	if err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("count the review round for the prompt", zap.String("run", r.ID.Hex()), zap.Error(err))
		return 0
	}
	return n
}
