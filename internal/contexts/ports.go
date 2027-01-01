package contexts

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Registry is the stored contexts the service works on (Store).
type Registry interface {
	List(ctx context.Context) ([]Context, error)
	Find(ctx context.Context, name string) (*Context, error)
	Insert(ctx context.Context, c *Context) error
	Describe(ctx context.Context, c *Context) error
}

// Rows is the contexts collection as Delete and Retag remove from it.
type Rows interface {
	DeleteOne(ctx context.Context, filter any,
		opts ...options.Lister[options.DeleteOneOptions]) (*mongo.DeleteResult, error)
}

// Tasks is the tasks collection as merges, deletes and use counts need it.
type Tasks interface {
	UpdateMany(ctx context.Context, filter, update any,
		opts ...options.Lister[options.UpdateManyOptions]) (*mongo.UpdateResult, error)
	CountDocuments(ctx context.Context, filter any,
		opts ...options.Lister[options.CountOptions]) (int64, error)
	Aggregate(ctx context.Context, pipeline any,
		opts ...options.Lister[options.AggregateOptions]) (*mongo.Cursor, error)
}
