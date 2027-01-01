package reaction

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// withElsewhere adds to what was said on the task the verdicts of the other tasks that have
// its commits, with the lines they are read against; no comments when they have none. The
// review of a follow-up reads the commits that ride in its pull request.
func (g *Gate) withElsewhere(ctx context.Context, taskID bson.ObjectID, said []*taskmodel.Comment, rec *deliverymodel.Delivery, sha string, codexOnly bool) ([]*taskmodel.Comment, []taskmodel.Line, error) {
	if g.Filed == nil {
		return nil, nil, nil
	}
	there, err := delivery.Elsewhere(ctx, g.Plan.Deliveries, g.Filed, taskID, rec, append(taskmodel.Named(said), sha))
	if err != nil {
		return nil, nil, err
	}
	others := taskmodel.Bearing(said, there.Verdicts, there.Lines, sha, codexOnly)
	if len(others) == 0 {
		return nil, nil, nil
	}
	return taskmodel.WithOthers(said, others), there.Lines, nil
}
