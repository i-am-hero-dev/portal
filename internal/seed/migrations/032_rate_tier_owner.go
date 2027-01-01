package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/owneremail"
)

// RateTierOwner gives the owner's own accounts the advanced request-rate
// level (1200 a minute per token instead of 300). The owners are the e-mails
// of FEEDBACK_ADMIN_EMAILS, the same list that opens /admin; the seed command
// has the config, so it passes the list in. Everyone else keeps no rateTier,
// which reads as simple.
//
// Idempotent, and it only sets advanced where no level is stored yet: an
// owner who later switched their own account to simple on /admin is not
// moved back by a re-run. An empty list changes nothing (and says so in the
// log): the owners can still be set on /admin.
func RateTierOwner(session *mg.Session, ownerEmails []string, log *zap.Logger) seed.Migration {
	emails := owneremail.Normalize(ownerEmails)
	return seed.Migration{
		Version:     32,
		Description: "rate level advanced for the owner accounts (FEEDBACK_ADMIN_EMAILS)",
		Up: func(ctx context.Context) error {
			if len(emails) == 0 {
				log.Warn("rate level migration: FEEDBACK_ADMIN_EMAILS is empty, no owner set to advanced")
				return nil
			}
			res, err := session.Collection("users").UpdateMany(ctx,
				bson.D{
					{Key: "email", Value: bson.D{{Key: "$in", Value: emails}}},
					{Key: "rateTier", Value: nil}, // nil matches a missing level
				},
				bson.D{{Key: "$set", Value: bson.D{{Key: "rateTier", Value: string(bmodel.RateAdvanced)}}}},
			)
			if err != nil {
				return fmt.Errorf("set owner rate level: %w", err)
			}
			log.Info("rate level migration done", zap.Int64("advanced", res.ModifiedCount))
			return nil
		},
	}
}
