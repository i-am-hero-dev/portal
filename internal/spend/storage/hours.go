// Package storage keeps the spend of every task by hour. The waiter writes
// the rows; the project page only sums the few it shows.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

const (
	hoursCollection = "spend_hours"
	marksCollection = "spend_marks"
	fieldProject    = "projectID"
	fieldTask       = "taskID"
	fieldSource     = "source"
	fieldTokens     = "unpricedTokens"
	fieldModels     = "models"
)

// HourStorage implements spend.HourStore and spend.HourReader.
type HourStorage struct {
	hours, marks, tasks *mongo.Collection
}

// NewHourStorage creates the storage.
func NewHourStorage(s *mg.Session) *HourStorage {
	return &HourStorage{hours: s.Collection(hoursCollection), marks: s.Collection(marksCollection), tasks: s.Collection("tasks")}
}

// EnsureIndexes: one row per source, task and hour, and the chart's read.
func (s *HourStorage) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.hours, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSource, Value: 1}, {Key: fieldTask, Value: 1}, {Key: "hour", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: "hour", Value: 1}}},
		// What the sessions of some tasks cost (SessionSums).
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldTask, Value: 1}, {Key: fieldSource, Value: 1}}},
	}); err != nil {
		return fmt.Errorf("ensure spend hour indexes: %w", err)
	}
	return nil
}

// Replace makes rows the only ones of the source, for the tenant of ctx. New
// rows go in before old ones go out, so a reader never sees the source empty;
// running it again changes nothing. Rows that are already stored are not written
// again. It returns the projects whose numbers changed, also with an error once
// writing began: the next run finds the new rows stored and would not name them.
// A run cut before the old rows went out leaves both; the next one drops them.
func (s *HourStorage) Replace(ctx context.Context, source string, rows []model.HourSpend) ([]bson.ObjectID, error) {
	stored, err := s.stored(ctx, source)
	if err != nil {
		return nil, err
	}
	changed := changedProjects(stored, rows)
	if len(changed) == 0 {
		return nil, nil
	}
	rev := bson.NewObjectID()
	if len(rows) > 0 {
		writes := make([]mongo.WriteModel, len(rows))
		for i := range rows {
			r := &rows[i]
			writes[i] = mongo.NewUpdateOneModel().SetUpsert(true).
				SetFilter(mg.MustWithTenant(ctx, bson.D{{Key: fieldSource, Value: source}, {Key: fieldTask, Value: r.TaskID}, {Key: "hour", Value: r.Hour}})).
				SetUpdate(bson.D{{Key: "$set", Value: bson.D{
					{Key: fieldProject, Value: r.ProjectID}, {Key: "usd", Value: r.USD}, {Key: fieldTokens, Value: r.UnpricedTokens}, {Key: fieldModels, Value: r.Models}, {Key: "rev", Value: rev},
				}}})
		}
		if _, err := s.hours.BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(false)); err != nil {
			return changed, fmt.Errorf("write spend hours: %w", err)
		}
	}
	old := mg.MustWithTenant(ctx, bson.D{{Key: fieldSource, Value: source}, {Key: "rev", Value: bson.D{{Key: "$ne", Value: rev}}}})
	if _, err := s.hours.DeleteMany(ctx, old); err != nil {
		return changed, fmt.Errorf("drop old spend hours: %w", err)
	}
	return changed, nil
}

// stored reads the rows of one source, for the tenant of ctx.
func (s *HourStorage) stored(ctx context.Context, source string) ([]model.HourSpend, error) {
	cur, err := s.hours.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSource, Value: source}}))
	if err != nil {
		return nil, fmt.Errorf("find spend hours: %w", err)
	}
	var out []model.HourSpend
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode spend hours: %w", err)
	}
	return out, nil
}

// Projects returns the project of each task, for the tenant of ctx. A task
// that is gone for good is missing.
func (s *HourStorage) Projects(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]bson.ObjectID, error) {
	out := map[bson.ObjectID]bson.ObjectID{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	cur, err := s.tasks.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: taskIDs}}}}),
		options.Find().SetProjection(bson.D{{Key: fieldProject, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find projects of tasks: %w", err)
	}
	var docs []struct {
		ID        bson.ObjectID `bson:"_id"`
		ProjectID bson.ObjectID `bson:"projectID"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode projects of tasks: %w", err)
	}
	for _, d := range docs {
		out[d.ID] = d.ProjectID
	}
	return out, nil
}

// Mark returns how far the kind was read; the zero Mark when never.
func (s *HourStorage) Mark(ctx context.Context, kind string) (model.Mark, error) {
	var m model.Mark
	err := s.marks.FindOne(ctx, bson.D{{Key: "_id", Value: kind}}).Decode(&m)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return m, fmt.Errorf("read spend mark: %w", err)
	}
	return m, nil
}

// SetMark stores how far the kind was read.
func (s *HourStorage) SetMark(ctx context.Context, kind string, m model.Mark) error {
	if _, err := s.marks.UpdateOne(ctx, bson.D{{Key: "_id", Value: kind}}, bson.D{{Key: "$set", Value: m}}, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("store spend mark: %w", err)
	}
	return nil
}

// Bars sums the project's rows in [from, to) per task and bar, a "day" or an
// "hour" of the time zone. No rows without a tenant.
func (s *HourStorage) Bars(ctx context.Context, projectID bson.ObjectID, from, to time.Time, unit string, loc *time.Location) ([]model.TaskBar, error) {
	if tenant.Get(ctx) == "" {
		return nil, errors.New("spend bars: no tenant")
	}
	match := mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: projectID}, {Key: "hour", Value: bson.D{{Key: "$gte", Value: from}, {Key: "$lt", Value: to}}}})
	trunc := bson.D{{Key: "$dateTrunc", Value: bson.D{{Key: "date", Value: "$hour"}, {Key: "unit", Value: unit}, {Key: "timezone", Value: loc.String()}}}}
	cur, err := s.hours.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: match}},
		{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: bson.D{{Key: "at", Value: trunc}, {Key: fieldTask, Value: "$" + fieldTask}}},
			{Key: "usd", Value: bson.D{{Key: "$sum", Value: "$usd"}}},
			{Key: fieldTokens, Value: bson.D{{Key: "$sum", Value: "$" + fieldTokens}}},
		}}},
		{{Key: "$project", Value: bson.D{{Key: "_id", Value: 0}, {Key: "at", Value: "$_id.at"}, {Key: fieldTask, Value: "$_id." + fieldTask}, {Key: "usd", Value: 1}, {Key: fieldTokens, Value: 1}}}},
	})
	if err != nil {
		return nil, fmt.Errorf("sum spend hours: %w", err)
	}
	var out []model.TaskBar
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode spend hours: %w", err)
	}
	return out, nil
}
