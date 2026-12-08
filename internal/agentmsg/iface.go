package agentmsg

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Storage persists messages. Tenant-scoped by ctx.
type Storage interface {
	Insert(ctx context.Context, m *Message) error
	// Pending returns unacked messages of the tasks, oldest first.
	Pending(ctx context.Context, taskIDs []bson.ObjectID, limit int) ([]Message, error)
	// MarkDelivered sets deliveredAt/Via on messages not delivered yet.
	MarkDelivered(ctx context.Context, ids []bson.ObjectID, via string, at time.Time) error
	// Ack acks messages of the tasks (all pending ones when ids is empty).
	Ack(ctx context.Context, taskIDs, ids []bson.ObjectID, at time.Time) (int64, error)
}

// TaskReader loads tasks in the request's tenant and area scope (the task
// storage; it applies the token's areas, so a Work token never reads a Home
// task's messages).
type TaskReader interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	FindByKey(ctx context.Context, key string) (*taskmodel.Task, error)
	// ClaimedBy lists the tasks the actor holds an active claim on.
	ClaimedBy(ctx context.Context, actorID string, now time.Time) ([]*taskmodel.Task, error)
}
