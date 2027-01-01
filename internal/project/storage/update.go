package storage

import (
	"context"
	"fmt"
	"reflect"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// guarded are the fields a person and an agent both write; a write of one holds
// only while it still has the value it was read with.
func guarded(p *model.Project) bson.D {
	return bson.D{
		{Key: "name", Value: p.Name},
		{Key: "description", Value: p.Description},
		{Key: "overview", Value: p.Overview},
		{Key: "type", Value: p.Type},
		{Key: "status", Value: p.Status},
		{Key: "area", Value: p.Area},
		{Key: "reviewEveryDays", Value: p.ReviewEveryDays},
	}
}

// plain are times and settings that are set as a whole: the last write stands.
func plain(p *model.Project) bson.D {
	return bson.D{
		{Key: "overviewUpdatedAt", Value: p.OverviewUpdatedAt},
		{Key: "lastReviewedAt", Value: p.LastReviewedAt},
		{Key: "settings.statusWorkflow", Value: p.Settings.StatusWorkflow},
		{Key: "settings.stuckAfterMinutes", Value: p.Settings.StuckAfterMinutes},
		{Key: "settings.paceRepairsPct", Value: p.Settings.PaceRepairsPct},
		{Key: "settings.paceTakenBack", Value: p.Settings.PaceTakenBack},
	}
}

// Update implements project.Storage. The old values are a part of the filter, so
// the check and the write are one step in the database.
func (s *MongoStorage) Update(ctx context.Context, before, after *model.Project) error {
	mine := areascope.ProjectFilter(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: before.ID}}))
	filter := bson.D{{Key: "$and", Value: bson.A{mine}}}
	var set bson.D

	was, now := guarded(before), guarded(after)
	for i := range now {
		if was[i].Value != now[i].Value {
			set = append(set, now[i])
			filter = append(filter, bson.E{Key: was[i].Key, Value: asRead(was[i].Value)})
		}
	}
	was, now = plain(before), plain(after)
	for i := range now {
		if !reflect.DeepEqual(was[i].Value, now[i].Value) {
			set = append(set, now[i])
		}
	}
	after.UpdatedAt = s.timeFn()
	set = append(set, bson.E{Key: "updatedAt", Value: after.UpdatedAt})

	result, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}})
	if mongo.IsDuplicateKeyError(err) {
		return errx.Conflict("project with this name already exists")
	}
	if err != nil {
		return fmt.Errorf("update project: %w", err)
	}
	if result.MatchedCount > 0 {
		return nil
	}
	n, err := s.coll.CountDocuments(ctx, mine)
	if err != nil {
		return fmt.Errorf("look for the project: %w", err)
	}
	if n == 0 {
		return project.ErrProjectNotFound
	}
	return project.ErrProjectChanged
}

// asRead matches a value as the model holds it: an empty one may be missing in
// the document.
func asRead(v any) any {
	if reflect.ValueOf(v).IsZero() {
		return bson.D{{Key: "$in", Value: bson.A{v, nil}}}
	}
	return v
}
