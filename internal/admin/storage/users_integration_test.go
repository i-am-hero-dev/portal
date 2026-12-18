//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/admin/storage"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// The level is stored on the user, read back by the list and by the limiter's
// lookup; the demo account, deleted users and unknown ids are never changed,
// and an e-mail search is literal text, not a pattern.
func TestUsers_RateTier(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_admin_users")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })

	now := utc.Now()
	alice, bob, gone, demo := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	insert(t, ses, "users",
		bson.D{{Key: "_id", Value: alice}, {Key: "tenantID", Value: alice.Hex()}, {Key: "email", Value: "alice@example.org"}, {Key: "createdAt", Value: now}},
		bson.D{{Key: "_id", Value: bob}, {Key: "tenantID", Value: bob.Hex()}, {Key: "email", Value: "bob.smith@example.org"}, {Key: "rateTier", Value: "advanced"}, {Key: "createdAt", Value: now.Add(-time.Hour)}},
		bson.D{{Key: "_id", Value: gone}, {Key: "tenantID", Value: gone.Hex()}, {Key: "email", Value: "gone@example.org"}, {Key: "deletedAt", Value: now}, {Key: "createdAt", Value: now}},
		bson.D{{Key: "_id", Value: demo}, {Key: "tenantID", Value: demomode.UserID}, {Key: "email", Value: "demo@example.org"}, {Key: "createdAt", Value: now}},
	)
	st := storage.New(ses)

	list, err := st.ListUsers(ctx, "", 10)
	require.NoError(t, err)
	require.Len(t, list, 2, "deleted and demo accounts are not listed")
	require.Equal(t, "alice@example.org", list[0].Email, "newest first")
	require.Equal(t, bmodel.RateSimple, list[0].RateTier, "no stored level reads as simple")
	require.Equal(t, bmodel.RateAdvanced, list[1].RateTier)

	part, err := st.ListUsers(ctx, "BOB.", 10)
	require.NoError(t, err)
	require.Len(t, part, 1, "search is case-insensitive")
	none, err := st.ListUsers(ctx, ".*", 10)
	require.NoError(t, err)
	require.Empty(t, none, "the search text is literal, a pattern matches nothing")

	got, err := st.SetRateTier(ctx, alice.Hex(), bmodel.RateAdvanced)
	require.NoError(t, err)
	require.Equal(t, bmodel.RateAdvanced, got.RateTier)
	tier, err := st.RateTierOf(ctx, alice.Hex())
	require.NoError(t, err)
	require.Equal(t, bmodel.RateAdvanced, tier)

	for _, id := range []string{gone.Hex(), demo.Hex(), bson.NewObjectID().Hex(), "not-an-id"} {
		_, err = st.SetRateTier(ctx, id, bmodel.RateAdvanced)
		require.Equal(t, 404, errx.HTTPStatus(err), id)
	}

	tier, err = st.RateTierOf(ctx, demomode.UserID)
	require.NoError(t, err)
	require.Equal(t, bmodel.RateSimple, tier, "a tenant that is no user is simple")
}

// The list carries plan, source, last seen and the live task count; the detail
// adds the sign-up record and the counts of what the account holds. A user
// with no subscription is free, and deleted tasks do not count.
func TestUsers_ListAndDetail_PlanSourceAndCounts(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_admin_user_detail")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })

	now := utc.Now()
	alice, bob := bson.NewObjectID(), bson.NewObjectID()
	insert(t, ses, "users",
		bson.D{{Key: "_id", Value: alice}, {Key: "tenantID", Value: alice.Hex()}, {Key: "email", Value: "alice@example.org"}, {Key: "displayName", Value: "Alice"},
			{Key: "createdAt", Value: now}, {Key: "lastSeenAt", Value: now},
			{Key: "authProviders", Value: bson.A{bson.D{{Key: "provider", Value: "github"}}}},
			{Key: "signup", Value: bson.D{{Key: "provider", Value: "github"}, {Key: "country", Value: "UA"}, {Key: "referrer", Value: "news.example.com"}, {Key: "utmSource", Value: "x"}}}},
		bson.D{{Key: "_id", Value: bob}, {Key: "tenantID", Value: bob.Hex()}, {Key: "email", Value: "bob@example.org"}, {Key: "createdAt", Value: now.Add(-time.Hour)}},
	)
	insert(t, ses, "subscriptions", bson.D{{Key: "tenantID", Value: alice.Hex()}, {Key: "plan", Value: "owner"}})
	insert(t, ses, "tasks",
		bson.D{{Key: "tenantID", Value: alice.Hex()}}, bson.D{{Key: "tenantID", Value: alice.Hex()}},
		bson.D{{Key: "tenantID", Value: alice.Hex()}, {Key: "deletedAt", Value: now}},
		bson.D{{Key: "tenantID", Value: bob.Hex()}},
	)
	insert(t, ses, "projects", bson.D{{Key: "tenantID", Value: alice.Hex()}}, bson.D{{Key: "tenantID", Value: alice.Hex()}, {Key: "deletedAt", Value: now}})
	insert(t, ses, "runners", bson.D{{Key: "tenantID", Value: alice.Hex()}}, bson.D{{Key: "tenantID", Value: alice.Hex()}, {Key: "revokedAt", Value: now}})
	insert(t, ses, "api_tokens", bson.D{{Key: "tenantID", Value: alice.Hex()}}, bson.D{{Key: "tenantID", Value: alice.Hex()}, {Key: "runID", Value: "r1"}})
	st := storage.New(ses)

	list, err := st.ListUsers(ctx, "", 10)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, bmodel.Plan("owner"), list[0].Plan)
	require.EqualValues(t, 2, list[0].Tasks, "a deleted task is not counted")
	require.Equal(t, "UA · news.example.com · x", list[0].Source)
	require.NotNil(t, list[0].LastSeenAt)
	require.Equal(t, bmodel.PlanFree, list[1].Plan, "no subscription reads as free")
	require.EqualValues(t, 1, list[1].Tasks)
	require.Empty(t, list[1].Source)
	require.Nil(t, list[1].LastSeenAt)

	d, err := st.UserDetail(ctx, alice.Hex())
	require.NoError(t, err)
	require.Equal(t, "Alice", d.DisplayName)
	require.Equal(t, []string{"github"}, d.Providers)
	require.Equal(t, "UA", d.Signup.Country)
	require.EqualValues(t, 2, d.Tasks)
	require.EqualValues(t, 1, d.Projects)
	require.EqualValues(t, 1, d.Runners, "a revoked runner is not counted")
	require.EqualValues(t, 1, d.Tokens, "a run's short token is not counted")

	for _, id := range []string{bson.NewObjectID().Hex(), "not-an-id"} {
		_, err = st.UserDetail(ctx, id)
		require.Equal(t, 404, errx.HTTPStatus(err), id)
	}
}
