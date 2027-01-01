package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

const (
	numberField      = "number"
	deferUntilField  = "deferUntil"
	deferReasonField = "deferReason"
)

// FindAllByProjectID returns a project's tasks including subtasks, newest
// first. FindByProjectID leaves subtasks out (the project page nests them);
// a filtered list (MCP list_tasks by status or tag) must see them too.
func (s *MongoStorage) FindAllByProjectID(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
	})
	cursor, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: numberField, Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find all tasks by project: %w", err)
	}
	var tasks []*model.Task
	if err := cursor.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode tasks: %w", err)
	}
	return tasks, nil
}

// FindSummaries keeps descriptions, attachments and histories out of the list.
// The first batch covers large projects without the driver's default 101-row split.
func (s *MongoStorage) FindSummaries(ctx context.Context, f *task.SummaryFilter) ([]*model.Task, map[bson.ObjectID]string, error) {
	filter := bson.D{{Key: "projectID", Value: bson.M{"$in": f.ProjectIDs}}, {Key: "deletedAt", Value: nil}}
	if f.Status != "" {
		filter = append(filter, bson.E{Key: "status", Value: f.Status})
	}
	if len(f.Refs) > 0 {
		filter = append(filter, namedBy(f.Refs))
	}
	projection := bson.M{
		"key": 1, "projectID": 1, "parentTaskID": 1,
		"title": 1, "status": 1, heldFromField: 1, "type": 1, "priority": 1, "tags": 1,
		claimField: 1, "updatedAt": 1, "assigneeID": 1, "flagged": 1,
		deferUntilField: 1, "dueAt": 1, "tier": 1, "cancelReason": 1,
		"dependsOn": 1, "createdAt": 1, "createdBy": 1,
	}
	const batch = 4096
	opts := options.Find().SetProjection(projection).SetBatchSize(batch).SetSort(bson.D{{Key: "projectID", Value: 1}, {Key: numberField, Value: -1}})
	cur, err := s.coll.Find(ctx, scoped(ctx, filter), opts)
	if err != nil {
		return nil, nil, fmt.Errorf("find task summaries: %w", err)
	}
	var rows []*model.Task
	if err = cur.All(ctx, &rows); err != nil {
		return nil, nil, fmt.Errorf("decode task summaries: %w", err)
	}
	keys := make(map[bson.ObjectID]string, len(rows))
	for _, t := range rows {
		keys[t.ID] = t.Key
	}
	// One read by id for the tasks named here but not in the list, however many.
	missing := unlisted(rows, keys)
	if len(missing) == 0 {
		return rows, keys, nil
	}
	named := scoped(ctx, bson.D{{Key: "_id", Value: bson.M{"$in": missing}}, {Key: "deletedAt", Value: nil}})
	cur, err = s.coll.Find(ctx, named, options.Find().SetProjection(bson.M{"key": 1}).SetBatchSize(batch))
	if err != nil {
		return nil, nil, fmt.Errorf("find keys of linked tasks: %w", err)
	}
	var found []struct {
		ID  bson.ObjectID `bson:"_id"`
		Key string        `bson:"key"`
	}
	if err = cur.All(ctx, &found); err != nil {
		return nil, nil, fmt.Errorf("decode keys of linked tasks: %w", err)
	}
	for _, p := range found {
		keys[p.ID] = p.Key
	}
	return rows, keys, nil
}

// namedBy matches the tasks with these keys or ids. Both parts have an index.
func namedBy(refs []string) bson.E {
	ids := bson.A{}
	for _, ref := range refs {
		if id, err := bson.ObjectIDFromHex(ref); err == nil {
			ids = append(ids, id)
		}
	}
	return bson.E{Key: "$or", Value: bson.A{
		bson.M{"key": bson.M{"$in": refs}},
		bson.M{"_id": bson.M{"$in": ids}},
	}}
}

// unlisted are the parents and dependencies of rows whose key is not in keys.
func unlisted(rows []*model.Task, keys map[bson.ObjectID]string) []bson.ObjectID {
	seen := map[bson.ObjectID]bool{}
	var out []bson.ObjectID
	add := func(id bson.ObjectID) {
		if _, listed := keys[id]; !listed && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, t := range rows {
		if t.ParentTaskID != nil {
			add(*t.ParentTaskID)
		}
		for _, id := range t.DependsOn {
			add(id)
		}
	}
	return out
}
