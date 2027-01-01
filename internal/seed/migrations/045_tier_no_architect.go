package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// builtinBefore is the version of the built-in tier set before it had no_architect.
const builtinBefore = "47066d90099c"

// TierNoArchitect gives the users whose tier set is still the untouched copy of
// the built-in one the new built-in set: without the flag every small fix would
// wait for the review of its text. A set that its owner edited stays as it is.
func TierNoArchitect(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     45,
		Description: "untouched copies of the built-in tier set get no_architect on fix and addition",
		Up: func(ctx context.Context) error {
			users := session.Collection("task_tier_user")
			cur, err := users.Find(ctx, bson.D{})
			if err != nil {
				return fmt.Errorf("find the tier sets: %w", err)
			}
			var rows []struct {
				ID    bson.ObjectID `bson:"_id"`
				Tiers bson.RawValue `bson:"tiers"`
			}
			if err = cur.All(ctx, &rows); err != nil {
				return fmt.Errorf("read the tier sets: %w", err)
			}
			changed := 0
			for _, r := range rows {
				var have tasktier.Set
				if err = r.Tiers.Unmarshal(&have); err != nil {
					return fmt.Errorf("read the tier set %s: %w", r.ID.Hex(), err)
				}
				if have.Version() != builtinBefore {
					continue
				}
				set := bson.D{{Key: "$set", Value: bson.D{{Key: "tiers", Value: tasktier.Builtin()}, {Key: "updatedAt", Value: utc.Now()}}}}
				// Only the set that was read: its owner may have saved another one since.
				res, uerr := users.UpdateOne(ctx, bson.D{{Key: "_id", Value: r.ID}, {Key: "tiers", Value: r.Tiers}}, set)
				if uerr != nil {
					return fmt.Errorf("update a tier set: %w", uerr)
				}
				changed += int(res.ModifiedCount)
			}
			log.Info("tier sets with no_architect", zap.Int("changed", changed), zap.Int("sets", len(rows)))
			return nil
		},
	}
}
