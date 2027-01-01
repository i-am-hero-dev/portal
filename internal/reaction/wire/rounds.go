package wire

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// Rounds counts the review round that a checker is told before it reads. The verdict is
// counted again when it comes (okStands.round, Checks): an ok or a back may be in between.
type Rounds struct {
	Records interface {
		Get(ctx context.Context, id bson.ObjectID) (*reaction.Record, error)
	}
	Saved    reaction.ByTask // the verdicts that have no comment yet; nil: none
	Comments interface {
		FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	}
}

// Of is the round of the automatic review reactionID, and without one that of a check run.
// A review of a commit of main for the release is no round of the task: 0.
func (w *Rounds) Of(ctx context.Context, taskID, reactionID bson.ObjectID) (int, error) {
	if !reactionID.IsZero() {
		r, err := w.Records.Get(ctx, reactionID)
		if err != nil {
			return 0, fmt.Errorf("load the review: %w", err)
		}
		if r.ForRelease {
			return 0, nil
		}
	}
	comments, err := w.Comments.FindByTaskID(ctx, taskID)
	if err != nil {
		return 0, fmt.Errorf("load the verdicts: %w", err)
	}
	return reaction.RoundOf(ctx, w.Saved, taskID, comments)
}
