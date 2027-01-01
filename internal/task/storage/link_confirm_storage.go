// Package storage — link_confirm_storage.go marks one agent-added link as
// confirmed by the owner (HERO-274).
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// ConfirmLink clears byAgent on the link with this URL, so vault_link treats
// it as a person's link. The positional $ update touches only that element;
// a missing task or link is NotFound.
func (s *MongoStorage) ConfirmLink(ctx context.Context, taskID bson.ObjectID, url, person string) error {
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, ownLink(ctx, url, person),
	}), bson.D{{Key: "$set", Value: bson.D{{Key: "links.$.byAgent", Value: false}, {Key: "updatedAt", Value: s.timeFn()}}}, nextRev()})
	if err != nil {
		return fmt.Errorf("confirm link: %w", err)
	}
	if res.MatchedCount == 0 {
		if _, findErr := s.FindByID(ctx, taskID); findErr != nil {
			return findErr
		}
		return errx.NotFound("no link with this url on the task")
	}
	return nil
}
