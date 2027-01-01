// Package storage — tag_storage.go implements atomic updates of the embedded
// tags array on task documents (add one key:value, remove one value or a key).
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// valueMatch matches a tag value; an empty value also matches a missing
// field (omitempty stores "home" without a value).
func valueMatch(v string) any {
	if v == "" {
		return bson.D{{Key: "$in", Value: bson.A{nil, ""}}}
	}
	return v
}

// SetTag adds the key:value pair (HERO-81: a key may hold several values,
// e.g. person:a and person:b). Adding a pair the task already has is a
// no-op. One atomic push guarded by "pair not present" and the size cap, so
// concurrent adds of the same pair cannot create a duplicate.
func (s *MongoStorage) SetTag(ctx context.Context, taskID bson.ObjectID, tag model.TagPair, by, byID string) error {
	now := s.timeFn()
	logged := tagLogEntry(model.TagChange{Key: tag.Key, Value: tag.Value, By: by, ByID: byID, At: now})
	pushFilter := scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
		{Key: "tags", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
			{Key: "key", Value: tag.Key}, {Key: "value", Value: valueMatch(tag.Value)},
		}}}}}},
		// "tags.<cap-1>" missing means fewer than MaxTagsPerTask tags.
		{Key: fmt.Sprintf("tags.%d", model.MaxTagsPerTask-1), Value: bson.D{{Key: "$exists", Value: false}}},
	})
	res, err := s.coll.UpdateOne(ctx, pushFilter, bson.D{
		{Key: opPush, Value: bson.D{{Key: "tags", Value: tag}, logged}},
		{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: now}}},
		nextRev(),
		// The tag's words become searchable; a removed tag leaves its words
		// (an extra candidate only, the ranker reads the real tags).
		{Key: "$addToSet", Value: bson.D{{Key: fieldSearchTokens, Value: bson.D{{Key: "$each", Value: search.TagTokens(tag)}}}}},
	})
	if err != nil {
		return fmt.Errorf("add tag: %w", err)
	}
	if res.MatchedCount > 0 {
		return nil
	}
	// Not pushed: the task is gone, already has this pair, or is full.
	t, err := s.FindByID(ctx, taskID)
	if err != nil {
		return err
	}
	for _, have := range t.Tags {
		if have == tag {
			return nil
		}
	}
	return errx.Validation(fmt.Sprintf("a task can have at most %d tags", model.MaxTagsPerTask))
}

// RemoveTag removes tag.Key:tag.Value, or every value of tag.Key when
// tag.Value is empty. Returns NotFound when nothing matched.
func (s *MongoStorage) RemoveTag(ctx context.Context, taskID bson.ObjectID, tag model.TagPair, by, byID string) error {
	now := s.timeFn()
	elem := bson.D{{Key: "key", Value: tag.Key}}
	if tag.Value != "" {
		elem = append(elem, bson.E{Key: "value", Value: tag.Value})
	}
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
		{Key: "tags", Value: bson.D{{Key: "$elemMatch", Value: elem}}},
	})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{
		{Key: "$pull", Value: bson.D{{Key: "tags", Value: elem}}},
		{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: now}}},
		nextRev(),
		{Key: opPush, Value: bson.D{tagLogEntry(model.TagChange{Key: tag.Key, Value: tag.Value, Removed: true, By: by, ByID: byID, At: now})}},
	})
	if err != nil {
		return fmt.Errorf("remove tag: %w", err)
	}
	if res.MatchedCount == 0 {
		if _, findErr := s.FindByID(ctx, taskID); findErr != nil {
			return findErr
		}
		return errx.NotFound("tag not found on this task")
	}
	return nil
}

// tagLogEntry is the "$push" field that appends one entry to tagHistory in
// the same update as the tag change (atomic), keeping the newest
// MaxTagHistory entries.
func tagLogEntry(c model.TagChange) bson.E {
	return bson.E{Key: "tagHistory", Value: bson.D{
		{Key: opEach, Value: bson.A{c}},
		{Key: opSlice, Value: -model.MaxTagHistory},
	}}
}
