package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// SetProdChecks stores the machine checks of the task's @prod scenarios
// (HERO-145). The whole list is replaced, so a retried activity writes the
// same result again.
func (s *MongoStorage) SetProdChecks(ctx context.Context, taskID bson.ObjectID, checks []model.ProdCheck) error {
	if checks == nil {
		checks = []model.ProdCheck{}
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "prodChecks", Value: checks}}}, nextChecks()})
	if err != nil {
		return fmt.Errorf("set prod checks: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("task not found")
	}
	return nil
}
