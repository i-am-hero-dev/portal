package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// RepoAddedBy notes who added the repos of a shared tenant that has one member:
// nobody else could have. Without it that person's own repos would stop
// reaching the tenant's inbox. In a tenant with more members it is not known,
// so those repos wait for the tick of the connection's owner. A re-run leaves
// what is noted.
func RepoAddedBy(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     41,
		Description: "note who added the repos of shared tenants with one member",
		Up: func(ctx context.Context) error {
			cur, err := session.Collection("tenants").Aggregate(ctx, bson.A{
				bson.D{{Key: "$match", Value: bson.D{{Key: "personal", Value: false}}}},
				bson.D{{Key: "$lookup", Value: bson.D{
					{Key: "from", Value: "tenant_members"}, {Key: "localField", Value: "_id"}, {Key: "foreignField", Value: "tenantID"}, {Key: "as", Value: "members"},
				}}},
				bson.D{{Key: "$match", Value: bson.D{{Key: "members", Value: bson.D{{Key: "$size", Value: 1}}}}}},
			})
			if err != nil {
				return fmt.Errorf("read shared tenants with one member: %w", err)
			}
			var tenants []struct {
				ID      bson.ObjectID `bson:"_id"`
				Members []struct {
					UserID bson.ObjectID `bson:"userID"`
				} `bson:"members"`
			}
			if err = cur.All(ctx, &tenants); err != nil {
				return fmt.Errorf("decode shared tenants: %w", err)
			}
			var repos int64
			for _, t := range tenants {
				res, err := session.Collection("agent_routes").UpdateMany(ctx, bson.D{
					{Key: "tenantID", Value: t.ID.Hex()},
					{Key: "kind", Value: "git_remote"},
					{Key: "status", Value: bson.D{{Key: "$ne", Value: "pending"}}},
					{Key: "addedBy", Value: bson.D{{Key: opExists, Value: false}}},
				}, bson.D{{Key: "$set", Value: bson.D{{Key: "addedBy", Value: t.Members[0].UserID.Hex()}}}})
				if err != nil {
					return fmt.Errorf("note who added the repos of tenant %s: %w", t.ID.Hex(), err)
				}
				repos += res.ModifiedCount
			}
			log.Info("repo added by migration done", zap.Int("tenants", len(tenants)), zap.Int64("repos", repos))
			return nil
		},
	}
}
