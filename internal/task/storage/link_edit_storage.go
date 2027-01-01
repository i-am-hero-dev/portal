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
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/vaultlink"
)

// AddLink replaces the link with the same URL in place, or pushes l when
// the task has fewer than MaxLinksPerTask links. log is pushed to
// linkHistory only for a new link (a retitle is not logged, like DiffLinks).
func (s *MongoStorage) AddLink(ctx context.Context, taskID bson.ObjectID, l model.Link, log model.LinkChange) error {
	now := s.timeFn()
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, ownLink(ctx, l.URL, l.ByPerson),
	}), bson.D{{Key: "$set", Value: bson.D{{Key: "links.$", Value: l}, {Key: "updatedAt", Value: now}}}, nextRev()})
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
		nextRev(),
	})
	if err != nil {
		return fmt.Errorf("add link: %w", err)
	}
	if res.MatchedCount == 0 {
		t, findErr := s.FindByID(ctx, taskID)
		if findErr != nil {
			return findErr
		}
		if t.HasOthersVaultLink(l.URL, l.ByPerson) {
			return model.ErrOthersVaultLink
		}
		return errx.Validation(fmt.Sprintf("a task can have at most %d links", model.MaxLinksPerTask))
	}
	return nil
}

// ownLink matches the task's link with this URL. A vault: link must also be
// person's own: the same text names a file in the vault of whoever added it.
// The condition is in the write, so a link that changes hands between a read
// and the write is not touched.
func ownLink(ctx context.Context, url, person string) bson.E {
	match := bson.D{{Key: "url", Value: url}}
	if vaultlink.IsRef(url) {
		mine := bson.A{person}
		if person == tenant.Get(ctx) { // stored before links named the person
			mine = append(mine, "", nil)
		}
		match = append(match, bson.E{Key: "byPerson", Value: bson.D{{Key: "$in", Value: mine}}})
	}
	return bson.E{Key: "links", Value: bson.D{{Key: "$elemMatch", Value: match}}}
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
		nextRev(),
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
		}), bson.D{{Key: "$set", Value: bson.D{{Key: field, Value: bson.A{}}}}, nextRev()})
		if err != nil {
			return fmt.Errorf("init %s: %w", field, err)
		}
	}
	return nil
}
