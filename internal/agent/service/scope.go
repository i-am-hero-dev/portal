// Package service — scope.go keeps plans and planning runs behind the area
// scope of the request.
package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/areascope"
)

// ensureTaskInScope makes plans and planning runs follow their task: their
// collections have no projectID, so an area-limited token is checked by
// looking the task up (the task storage applies the scope and answers
// "not found" for tasks outside it). Unlimited requests skip the query.
func ensureTaskInScope(ctx context.Context, tasks task.Service, taskID bson.ObjectID) error {
	return areascope.CheckVia(ctx, func() error {
		_, err := tasks.GetByID(ctx, taskID.Hex())
		return err
	})
}
