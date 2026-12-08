// Package storage — link_edit_storage.go adds and removes single links
// atomically (HERO-71), the way tag_storage.go handles tags: the condition
// lives in the update filter, so concurrent writers never lose each other's
// links.
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// AddLink replaces the link with the same URL in place, or pushes l when
// the task has fewer than MaxLinksPerTask links. log is pushed to
// linkHistory only for a new link (a retitle is not logged, like DiffLinks).
func (s *MongoStorage) AddLink(ctx context.Context, taskID bson.ObjectID, l model.Link, log model.LinkChange) error {
	now := s.timeFn()
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "links.url", Value: l.URL},
	}), bson.D{{Key: "$set", Value: bson.D{{Key: "links.$", Value: l}, {Key: "updatedAt", Value: now}}}})
	if err != nil {
		return fmt.Errorf("replace link: %w", err)
	}
	if res.MatchedCount > 0 {
		return nil
	}
	if err = s.nullArraysToEmpty(ctx, taskID); err != nil {
		return err
	}
	res, err = s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
		{Key: "links.url", Value: bson.D{{Key: "$ne", Value: l.URL}}},
		// "links.<cap-1>" missing means fewer than MaxLinksPerTask links.
		{Key: fmt.Sprintf("links.%d", model.MaxLinksPerTask-1), Value: bson.D{{Key: "$exists", Value: false}}},
	}), bson.D{
		// One $push for both arrays: the link and its log entry land together.
		{Key: opPush, Value: bson.D{
			{Key: "links", Value: l},
			{Key: "linkHistory", Value: bson.D{{Key: opEach, Value: bson.A{log}}, {Key: opSlice, Value: -model.MaxLinkHistory}}},
		}},
		{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: now}}},
	})
	if err != nil {
		return fmt.Errorf("add link: %w", err)
	}
	if res.MatchedCount == 0 {
		if _, findErr := s.FindByID(ctx, taskID); findErr != nil {
			return findErr
		}
		return errx.Validation(fmt.Sprintf("a task can have at most %d links", model.MaxLinksPerTask))
	}
	return nil
}

// RemoveLink pulls the link with this URL and logs the removal.
func (s *MongoStorage) RemoveLink(ctx context.Context, taskID bson.ObjectID, url string, log model.LinkChange) error {
	now := s.timeFn()
	if err := s.nullArraysToEmpty(ctx, taskID); err != nil {
		return err
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "links.url", Value: url},
	}), withLinkLog(bson.D{
		{Key: "$pull", Value: bson.D{{Key: "links", Value: bson.D{{Key: "url", Value: url}}}}},
		{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: now}}},
	}, []model.LinkChange{log}))
	if err != nil {
		return fmt.Errorf("remove link: %w", err)
	}
	if res.MatchedCount == 0 {
		if _, findErr := s.FindByID(ctx, taskID); findErr != nil {
			return findErr
		}
		return errx.NotFound("no link with this url on the task")
	}
	return nil
}

// nullArraysToEmpty turns links / linkHistory stored as null (the general
// Update writes a nil slice as null) into [], because $push fails on null.
// Each $set only matches a null field, so it is idempotent and safe to race.
func (s *MongoStorage) nullArraysToEmpty(ctx context.Context, taskID bson.ObjectID) error {
	for _, field := range []string{"links", "linkHistory"} {
		_, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
			{Key: "_id", Value: taskID}, {Key: field, Value: bson.D{{Key: "$type", Value: "null"}}},
		}), bson.D{{Key: "$set", Value: bson.D{{Key: field, Value: bson.A{}}}}})
		if err != nil {
			return fmt.Errorf("init %s: %w", field, err)
		}
	}
	return nil
}
