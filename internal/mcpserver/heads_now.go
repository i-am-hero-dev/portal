package mcpserver

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// headsNow gives the gate of a report the pull requests of its task as GitHub has them.
type headsNow struct {
	pulls PullRequests
	task  *taskmodel.Task
}

func (h headsNow) OpenHeads(ctx context.Context, _ []bson.ObjectID) (map[bson.ObjectID]taskmodel.PullHeads, error) {
	heads, err := h.pulls.HeadsNow(ctx, h.task)
	return map[bson.ObjectID]taskmodel.PullHeads{h.task.ID: heads}, err
}
