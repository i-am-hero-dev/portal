package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// OpenQuestionsCount sets openQuestions, the number of unanswered questions,
// on every task that has a questions array. The count is kept in step by asking and
// answering from now on; this gives the tasks that already have questions
// the value the questions list and the nav badge read. It is computed from
// the array, so a re-run gives the same numbers.
func OpenQuestionsCount(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     35,
		Description: "count the open questions of each task into openQuestions",
		Up: func(ctx context.Context) error {
			open := bson.D{{Key: "$size", Value: bson.D{{Key: "$filter", Value: bson.D{
				{Key: "input", Value: "$questions"},
				{Key: "cond", Value: bson.D{{Key: "$eq", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$$this.answeredAt", nil}}}, nil}}}},
			}}}}}
			res, err := session.Collection("tasks").UpdateMany(ctx,
				bson.D{{Key: "questions", Value: bson.D{{Key: "$type", Value: "array"}}}},
				bson.A{bson.D{{Key: "$set", Value: bson.D{{Key: "openQuestions", Value: open}}}}})
			if err != nil {
				return fmt.Errorf("count open questions: %w", err)
			}
			log.Info("open questions count migration done", zap.Int64("tasks", res.ModifiedCount))
			return nil
		},
	}
}
