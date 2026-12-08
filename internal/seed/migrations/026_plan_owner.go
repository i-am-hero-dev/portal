package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// PlanOwner puts every account that exists today on the unlimited "owner"
// plan (HERO-260), so that introducing plans changes nothing for them, even
// if the default for new accounts is later set to something stricter.
//
//   - subscriptions without a plan get plan=owner;
//   - users without a subscription record get one (tier free, plan owner).
//
// Idempotent: it only fills what is missing and never touches a plan that is
// already set, so re-running it after an account was moved to another plan
// does not move it back. (The code also treats a missing plan as owner; this
// migration just makes the record say so.)
func PlanOwner(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     26,
		Description: "set plan=owner on existing subscriptions and create them for users without one",
		Database:    "mongodb",
		Up: func(ctx context.Context) error {
			subs := session.Collection("subscriptions")
			if _, err := subs.UpdateMany(ctx,
				bson.D{{Key: "plan", Value: nil}}, // nil matches a missing plan
				bson.D{{Key: "$set", Value: bson.D{{Key: "plan", Value: model.PlanOwner}}}},
			); err != nil {
				return fmt.Errorf("set owner plan on subscriptions: %w", err)
			}
			// MVP: tenantID = the user's id (see auth TenantInjection).
			cur, err := session.Collection("users").Find(ctx, bson.D{}, options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}))
			if err != nil {
				return fmt.Errorf("list users: %w", err)
			}
			defer cur.Close(ctx) //nolint:errcheck // read cursor at the end of a one-off migration
			now := utc.Now()
			for cur.Next(ctx) {
				var u struct {
					ID bson.ObjectID `bson:"_id"`
				}
				if err := cur.Decode(&u); err != nil {
					return fmt.Errorf("decode user: %w", err)
				}
				// $setOnInsert: an existing record (any plan) is left alone.
				if _, err := subs.UpdateOne(ctx,
					bson.D{{Key: "tenantID", Value: u.ID.Hex()}},
					bson.D{{Key: "$setOnInsert", Value: bson.D{
						{Key: "tier", Value: model.TierFree}, {Key: "plan", Value: model.PlanOwner},
						{Key: "changedAt", Value: now}, {Key: "createdAt", Value: now}, {Key: "updatedAt", Value: now},
					}}},
					options.UpdateOne().SetUpsert(true),
				); err != nil {
					return fmt.Errorf("create subscription for %s: %w", u.ID.Hex(), err)
				}
			}
			return cur.Err()
		},
	}
}
