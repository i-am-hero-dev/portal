package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// AuditStripTokens removes sealed OAuth provider tokens from old audit
// snapshots (HERO-354). Profile updates used to store the whole user, tokens
// included, as the audit entry's from/to; new entries go through
// User.WithoutProviderTokens, this clears the ones written before. Idempotent:
// $unset of a missing field changes nothing.
func AuditStripTokens(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     31,
		Description: "audit_logs: drop sealed OAuth tokens from user snapshots (HERO-354)",
		Up: func(ctx context.Context) error {
			coll := session.Collection("audit_logs")
			for _, side := range []string{"from", "to"} {
				filter := bson.D{{Key: side + ".authProviders.0", Value: bson.D{{Key: "$type", Value: "object"}}}}
				update := bson.D{{Key: "$unset", Value: bson.D{
					{Key: side + ".authProviders.$[].accessToken", Value: ""},
					{Key: side + ".authProviders.$[].refreshToken", Value: ""},
				}}}
				if _, err := coll.UpdateMany(ctx, filter, update); err != nil {
					return fmt.Errorf("strip %s tokens: %w", side, err)
				}
			}
			return nil
		},
	}
}
