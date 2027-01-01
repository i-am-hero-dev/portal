package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// Contexts registers every plain tag already used on tasks as a context
// (HERO-319), so the new gate does not refuse tags that are in use today.
// They get no description and needsDescription=true; an agent writes the
// descriptions later through create_context.
//
// Idempotent: an upsert with $setOnInsert never touches a context that is
// already there, described or not.
func Contexts(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     29,
		Description: "register plain tags in use as contexts without a description (HERO-319)",
		Up: func(ctx context.Context) error {
			cur, err := session.Collection("tasks").Aggregate(ctx, bson.A{
				bson.D{{Key: "$unwind", Value: "$tags"}},
				bson.D{{Key: "$match", Value: bson.D{{Key: "tags.value", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}}}},
				bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: bson.D{{Key: "t", Value: "$tenantID"}, {Key: "k", Value: "$tags.key"}}}}}},
			})
			if err != nil {
				return fmt.Errorf("list plain tags: %w", err)
			}
			var rows []struct {
				ID struct {
					Tenant string `bson:"t"`
					Key    string `bson:"k"`
				} `bson:"_id"`
			}
			if err := cur.All(ctx, &rows); err != nil {
				return fmt.Errorf("decode plain tags: %w", err)
			}
			coll := session.Collection(contexts.Collection)
			if err := contexts.NewStore(coll).EnsureIndexes(ctx); err != nil {
				return err
			}
			for _, r := range rows {
				if r.ID.Key == "repo" || r.ID.Key == "template" || r.ID.Tenant == "" {
					continue // keys that need a value are not contexts
				}
				filter := bson.D{{Key: "tenantID", Value: r.ID.Tenant}, {Key: "userID", Value: r.ID.Tenant}, {Key: "name", Value: r.ID.Key}}
				_, err := coll.UpdateOne(ctx, filter, bson.D{{Key: "$setOnInsert", Value: bson.D{
					{Key: "description", Value: ""}, {Key: "needsDescription", Value: true},
					{Key: "createdBy", Value: "migration-029"}, {Key: "createdByType", Value: "system"}, {Key: "createdAt", Value: utc.Now()},
				}}}, options.UpdateOne().SetUpsert(true))
				if err != nil {
					return fmt.Errorf("register context %s: %w", r.ID.Key, err)
				}
			}
			return nil
		},
	}
}
