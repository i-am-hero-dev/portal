// Package storage keeps the pace of the projects in MongoDB and reads the tasks it is
// counted from.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/pace"
	"iamhero.dev/internal/pace/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

const (
	fieldTenant  = "tenantID"
	fieldProject = "projectID"
	fieldDay     = "day"
)

var (
	_ pace.Store = (*Mongo)(nil)
	_ pace.Tasks = (*Mongo)(nil)
)

// Mongo keeps one row per project and day.
type Mongo struct{ rows, tasks *mongo.Collection }

// New creates the storage.
func New(ses *mg.Session) *Mongo {
	return &Mongo{rows: ses.Collection("project_pace"), tasks: ses.Collection("tasks")}
}

// EnsureIndexes: one row per project and day. Put relies on it being unique.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.rows, []mongo.IndexModel{{
		Keys:    bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldDay, Value: -1}},
		Options: options.Index().SetUnique(true),
	}}); err != nil {
		return fmt.Errorf("ensure pace indexes: %w", err)
	}
	return nil
}

// Put implements pace.Store. Counts of the same day can run at once: only a row whose
// count began no later is replaced. An activity calls it, so a missing tenant is an error,
// no panic.
func (s *Mongo) Put(ctx context.Context, row *model.Row) error {
	if tenant.Get(ctx) == "" {
		return errx.Unauthorized("no tenant in the context")
	}
	row.TenantID = tenant.Get(ctx)
	filter := mg.WithTenant(ctx, bson.D{
		{Key: fieldProject, Value: row.ProjectID}, {Key: fieldDay, Value: row.Day},
		{Key: "begun", Value: bson.D{{Key: "$lte", Value: row.Begun}}},
	})
	put := func() error {
		_, err := s.rows.ReplaceOne(ctx, filter, row, options.Replace().SetUpsert(true))
		return err
	}
	err := put()
	if mongo.IsDuplicateKeyError(err) {
		// The day has a row that the filter did not find: a newer one, or one that came at
		// this moment and may be older. Only a second try tells them apart.
		err = put()
	}
	if mongo.IsDuplicateKeyError(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store pace: %w", err)
	}
	return nil
}

// Latest implements pace.Store.
func (s *Mongo) Latest(ctx context.Context, projectID bson.ObjectID) (*model.Row, error) {
	var row model.Row
	err := s.rows.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: projectID}}),
		options.FindOne().SetSort(bson.D{{Key: fieldDay, Value: -1}})).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, pace.ErrNotCounted
	}
	if err != nil {
		return nil, fmt.Errorf("find pace: %w", err)
	}
	return &row, nil
}

// MovedAroundDone implements pace.Tasks. It is called by an activity, like Put.
func (s *Mongo) MovedAroundDone(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]taskmodel.Task, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	cur, err := s.tasks.Find(ctx, mg.WithTenant(ctx, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil},
		{Key: "statusHistory", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
			{Key: "changedAt", Value: bson.D{{Key: "$gte", Value: since}}},
			{Key: "$or", Value: bson.A{bson.D{{Key: "to", Value: taskmodel.StatusDone}}, bson.D{{Key: "from", Value: bson.D{{Key: "$in", Value: taskmodel.ClosedStatuses()}}}}}},
		}}}},
	}), options.Find().SetProjection(bson.D{{Key: "type", Value: 1}, {Key: "statusHistory", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find done tasks: %w", err)
	}
	var out []taskmodel.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode done tasks: %w", err)
	}
	return out, nil
}
