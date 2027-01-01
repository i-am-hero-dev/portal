package automerge

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// read takes the records before the comments, see reaction.Snapshot.
func (g *HeadGate) read(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, reaction.ByTask, error) {
	saved, err := reaction.Snapshot(ctx, g.Records, taskID)
	if err != nil {
		return nil, nil, err
	}
	said, err := g.Verdicts.Verdicts(ctx, []bson.ObjectID{taskID})
	return said, saved, err
}
