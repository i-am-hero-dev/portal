package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

const (
	fieldUnfiled     = "review.unfiled"
	unfiledIndexName = "review_unfiled"
)

// unfiledIndex holds only the reviews with findings still to file, normally none.
func unfiledIndex() mongo.IndexModel {
	return mongo.IndexModel{
		Keys: bson.D{{Key: fieldCreatedAt, Value: 1}},
		Options: options.Index().SetName(unfiledIndexName).
			SetPartialFilterExpression(bson.D{{Key: fieldUnfiled, Value: bson.D{{Key: opExists, Value: true}}}}),
	}
}

// Unfiled returns the stored reviews of all tenants whose follow-ups are not in their
// task yet, the oldest first. For the sweep only: it has no tenant.
func (s *CommentMongoStorage) Unfiled(ctx context.Context) ([]*model.Comment, error) {
	cur, err := s.coll.Find(ctx,
		bson.D{{Key: fieldUnfiled, Value: bson.D{{Key: opExists, Value: true}}}, {Key: "deletedAt", Value: nil}},
		options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}}).
			SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "review", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the reviews with follow-ups to file: %w", err)
	}
	var out []*model.Comment
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the reviews with follow-ups to file: %w", err)
	}
	return out, nil
}

func unfiledFields() bson.D {
	return bson.D{{Key: fieldUnfiled, Value: ""}, {Key: "review.unfiledOf", Value: ""}}
}

// dropUnfiled takes a review off the list of the sweep without filing. It writes no task key,
// so a sweep with an old list never removes the one that was recorded meanwhile.
func (s *CommentMongoStorage) dropUnfiled(ctx context.Context, id bson.ObjectID) error {
	_, err := s.coll.UpdateOne(ctx,
		mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldUnfiled, Value: bson.D{{Key: opExists, Value: true}}}}),
		bson.D{{Key: "$unset", Value: unfiledFields()}})
	if err != nil {
		return fmt.Errorf("drop the follow-ups to file of the review: %w", err)
	}
	return nil
}
