package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/search"
	"iamhero.dev/internal/seed"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// searchTokensBatch is how many task updates go in one bulk write.
const searchTokensBatch = 500

// TaskSearchTokens writes searchTokens (search.IndexTokens) on every task,
// deleted ones included, so the search picks its candidates by index from
// the first request. New and edited tasks get them from the storage; this
// fills the tasks that existed before. It computes from the task itself, so
// a re-run gives the same words.
func TaskSearchTokens(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     36,
		Description: "store the search words of every task (searchTokens)",
		Up: func(ctx context.Context) error {
			coll := session.Collection("tasks")
			proj := bson.D{{Key: "key", Value: 1}, {Key: "title", Value: 1}, {Key: "description", Value: 1}, {Key: "tags", Value: 1}}
			cur, err := coll.Find(ctx, bson.D{}, options.Find().SetProjection(proj))
			if err != nil {
				return fmt.Errorf("read tasks: %w", err)
			}
			defer func() { _ = cur.Close(ctx) }() //nolint:errcheck // read-only cursor
			var batch []mongo.WriteModel
			total := 0
			flush := func() error {
				if len(batch) == 0 {
					return nil
				}
				if _, werr := coll.BulkWrite(ctx, batch); werr != nil {
					return fmt.Errorf("write search tokens: %w", werr)
				}
				total += len(batch)
				batch = batch[:0]
				return nil
			}
			for cur.Next(ctx) {
				var t taskmodel.Task
				if derr := cur.Decode(&t); derr != nil {
					return fmt.Errorf("decode task: %w", derr)
				}
				batch = append(batch, mongo.NewUpdateOneModel().
					SetFilter(bson.D{{Key: "_id", Value: t.ID}}).
					SetUpdate(bson.D{{Key: "$set", Value: bson.D{{Key: "searchTokens", Value: search.IndexTokens(&t)}}}}))
				if len(batch) >= searchTokensBatch {
					if ferr := flush(); ferr != nil {
						return ferr
					}
				}
			}
			if err := cur.Err(); err != nil {
				return fmt.Errorf("iterate tasks: %w", err)
			}
			if err := flush(); err != nil {
				return err
			}
			log.Info("task search tokens migration done", zap.Int("tasks", total))
			return nil
		},
	}
}
