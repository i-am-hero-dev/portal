package storage

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

const (
	linksField    = "links"
	linkKeyField  = "links.key"
	linkKindField = "links.kind"
)

// FindChecks returns the tasks with a checks link to taskID, newest first: every
// open one and at most closed of the closed ones, so a long history never hides
// a check that is due. One query on the {tenantID, links.key} index; the closed
// ones are cut here, so a check that closes meanwhile is not listed twice.
// Unlike the other link queries it returns cancelled tasks too: that a check was
// dropped is worth knowing.
func (s *MongoStorage) FindChecks(ctx context.Context, taskID bson.ObjectID, closed int) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, scoped(ctx, bson.D{
		{Key: linkKeyField, Value: model.ChecksKey(taskID)},
		{Key: "deletedAt", Value: nil},
	}), options.Find().
		SetProjection(bson.D{
			{Key: "key", Value: 1}, {Key: titleField, Value: 1}, {Key: "status", Value: 1}, {Key: deferUntilField, Value: 1},
			{Key: "dueAt", Value: 1}, {Key: completedAtField, Value: 1}, {Key: linksField, Value: 1},
		}).
		SetSort(bson.D{{Key: "_id", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find checks of a task: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode checks of a task: %w", err)
	}
	return slices.DeleteFunc(out, func(t *model.Task) bool {
		if !model.IsClosed(t.Status) {
			return false
		}
		closed--
		return closed < 0
	}), nil
}

// MoveCheck points the task's checks link with fromKey at another task: only
// its url and key change, so title, note and author stay, and the scenarios go: their
// ids are of the task before. It reports false,
// and changes nothing, when the task has a link to that other task already.
func (s *MongoStorage) MoveCheck(ctx context.Context, taskID bson.ObjectID, fromKey string, to model.Link, log []model.LinkChange) (bool, error) {
	if err := s.nullArraysToEmpty(ctx, taskID); err != nil {
		return false, err
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: linkKeyField, Value: bson.D{{Key: "$eq", Value: fromKey}, {Key: "$ne", Value: to.Key}}},
	}), withLinkLog(bson.D{
		{Key: "$unset", Value: bson.D{{Key: "links.$[check].scenarios", Value: ""}}}, // ids of the other task
		{Key: "$set", Value: bson.D{
			{Key: "links.$[check].url", Value: to.URL}, {Key: "links.$[check].key", Value: to.Key}, {Key: "updatedAt", Value: s.timeFn()},
		}},
		nextRev(),
	}, log), options.UpdateOne().SetArrayFilters([]any{bson.D{{Key: "check.key", Value: fromKey}}}))
	if err != nil {
		return false, fmt.Errorf("move checks link: %w", err)
	}
	return res.MatchedCount > 0, nil
}

// DropCheck removes the task's checks link with fromKey.
func (s *MongoStorage) DropCheck(ctx context.Context, taskID bson.ObjectID, fromKey string, log model.LinkChange) error {
	if err := s.nullArraysToEmpty(ctx, taskID); err != nil {
		return err
	}
	_, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: linkKeyField, Value: fromKey},
	}), withLinkLog(bson.D{
		{Key: "$pull", Value: bson.D{{Key: linksField, Value: bson.D{{Key: "key", Value: fromKey}}}}},
		{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: s.timeFn()}}},
		nextRev(),
	}, []model.LinkChange{log}))
	if err != nil {
		return fmt.Errorf("remove checks link: %w", err)
	}
	return nil
}
