package embedding

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// Related returns the stored related tasks of taskID in the caller's tenant
// (ids best first, with their scores) and true when a list was stored; false
// when the task has no vector or its list is not ranked yet.
func (s *Store) Related(ctx context.Context, taskID bson.ObjectID) (ids []bson.ObjectID, scores []float64, ok bool, err error) {
	var doc struct {
		Related   []bson.ObjectID `bson:"related"`
		Scores    []float64       `bson:"relatedScores"`
		RelatedAt any             `bson:"relatedAt"`
	}
	err = s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: taskID}}),
		options.FindOne().SetProjection(bson.D{{Key: "related", Value: 1}, {Key: "relatedScores", Value: 1}, {Key: "relatedAt", Value: 1}})).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("read related tasks: %w", err)
	}
	if doc.RelatedAt == nil {
		return nil, nil, false, nil
	}
	return doc.Related, doc.Scores, true, nil
}
