package migrations_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// Owners (by e-mail, any case in the list) get advanced, others stay without
// a level, an owner already moved to simple is not moved back, and a second
// run changes nothing.
func TestRateTierOwner(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_rate_tier_owner")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))

	users := ses.Collection("users")
	_, err = users.InsertMany(ctx, []any{
		bson.D{{Key: "email", Value: "owner@example.com"}},
		bson.D{{Key: "email", Value: "second@example.com"}, {Key: "rateTier", Value: "simple"}},
		bson.D{{Key: "email", Value: "bob@example.org"}},
	})
	require.NoError(t, err)

	m := migrations.RateTierOwner(ses, []string{" Owner@Example.com ", "second@example.com", ""}, zap.NewNop())
	require.NoError(t, m.Up(ctx))
	require.NoError(t, m.Up(ctx))

	tier := func(email string) any {
		var d struct {
			Tier any `bson:"rateTier"`
		}
		require.NoError(t, users.FindOne(ctx, bson.D{{Key: "email", Value: email}}).Decode(&d))
		return d.Tier
	}
	require.Equal(t, "advanced", tier("owner@example.com"))
	require.Equal(t, "simple", tier("second@example.com"))
	require.Nil(t, tier("bob@example.org"))
}
