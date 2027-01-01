package migrations

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/mg"
)

// PersonalTenants gives every existing user the personal tenant the sign-up
// now makes: a tenants record whose _id is the user's id, and the user's owner
// membership in it. Nothing else changes: every tenantID already written on
// tasks, projects and the rest is the user's id in hex, so it already points
// at this tenant, and no behaviour of a single user differs.
//
// Idempotent: the storage upserts with $setOnInsert on fixed keys, so a
// re-run, or a user who signed in between two runs, ends with exactly one
// tenant and one membership, and a role changed since is not reset. Every
// user document counts, deleted and demo ones too: their data still carries
// the tenantID. Rollback is dropping the two collections.
func PersonalTenants(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     33,
		Description: "personal tenant and owner membership for every existing user",
		Up: func(ctx context.Context) error {
			store := tenantstorage.New(session)
			if err := store.EnsureIndexes(ctx); err != nil {
				return err
			}
			cur, err := session.Collection("users").Find(ctx, bson.D{},
				options.Find().SetProjection(bson.D{{Key: "createdAt", Value: 1}}))
			if err != nil {
				return fmt.Errorf("read users: %w", err)
			}
			defer func() { _ = cur.Close(ctx) }()
			made := 0
			for cur.Next(ctx) {
				var u struct {
					ID        bson.ObjectID `bson:"_id"`
					CreatedAt time.Time     `bson:"createdAt"`
				}
				if err := cur.Decode(&u); err != nil {
					return fmt.Errorf("decode user: %w", err)
				}
				// The tenant is as old as the user; a user with no date gets the zero time.
				if err := store.EnsurePersonal(ctx, u.ID, u.CreatedAt); err != nil {
					return fmt.Errorf("user %s: %w", u.ID.Hex(), err)
				}
				made++
			}
			if err := cur.Err(); err != nil {
				return fmt.Errorf("read users: %w", err)
			}
			log.Info("personal tenants migration done", zap.Int("users", made))
			return nil
		},
	}
}
