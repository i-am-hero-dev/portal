package migrations_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// S1: every existing user (a deleted one too) gets a personal tenant with
// their id, owned by them, and an owner membership; the tasks and projects
// keep the tenantID they had; a second run changes nothing, and a name or role
// changed after the first run is not put back.
func TestPersonalTenants_ForEveryUser_NoOtherDocumentChanges(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_personal_tenants")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))

	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	alice, bob, gone := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err = ses.Collection("users").InsertMany(ctx, []any{
		bson.D{{Key: "_id", Value: alice}, {Key: "tenantID", Value: alice.Hex()}, {Key: "createdAt", Value: created}},
		bson.D{{Key: "_id", Value: bob}, {Key: "tenantID", Value: bob.Hex()}},
		bson.D{{Key: "_id", Value: gone}, {Key: "tenantID", Value: gone.Hex()}, {Key: "deletedAt", Value: created}},
	})
	require.NoError(t, err)
	_, err = ses.Collection("tasks").InsertOne(ctx, bson.D{{Key: "tenantID", Value: alice.Hex()}, {Key: "title", Value: "t"}})
	require.NoError(t, err)
	_, err = ses.Collection("projects").InsertOne(ctx, bson.D{{Key: "tenantID", Value: bob.Hex()}, {Key: "key", Value: "B"}})
	require.NoError(t, err)

	m := migrations.PersonalTenants(ses, zap.NewNop())
	require.NoError(t, m.Up(ctx))

	for _, id := range []bson.ObjectID{alice, bob, gone} {
		var tn struct {
			Name     string        `bson:"name"`
			OwnerID  bson.ObjectID `bson:"ownerID"`
			Personal bool          `bson:"personal"`
		}
		require.NoError(t, ses.Collection("tenants").FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&tn), id.Hex())
		require.Equal(t, id, tn.OwnerID)
		require.True(t, tn.Personal)
		var mem struct {
			Role string `bson:"role"`
		}
		require.NoError(t, ses.Collection("tenant_members").FindOne(ctx, bson.D{{Key: "tenantID", Value: id}, {Key: "userID", Value: id}}).Decode(&mem))
		require.Equal(t, "owner", mem.Role)
	}
	var a struct {
		CreatedAt time.Time `bson:"createdAt"`
	}
	require.NoError(t, ses.Collection("tenants").FindOne(ctx, bson.D{{Key: "_id", Value: alice}}).Decode(&a))
	require.True(t, created.Equal(a.CreatedAt), "the tenant is as old as the user")

	// No tenantID elsewhere changed.
	require.EqualValues(t, 1, count(t, ses, "tasks", bson.D{{Key: "tenantID", Value: alice.Hex()}}))
	require.EqualValues(t, 1, count(t, ses, "projects", bson.D{{Key: "tenantID", Value: bob.Hex()}}))
	require.EqualValues(t, 0, count(t, ses, "tasks", bson.D{{Key: "tenantID", Value: bson.D{{Key: "$ne", Value: alice.Hex()}}}}))

	// A change made since is kept by a second run, and nothing is doubled.
	_, err = ses.Collection("tenants").UpdateOne(ctx, bson.D{{Key: "_id", Value: bob}}, bson.D{{Key: "$set", Value: bson.D{{Key: "name", Value: "Home"}}}})
	require.NoError(t, err)
	require.NoError(t, m.Up(ctx))
	require.EqualValues(t, 3, count(t, ses, "tenants", bson.D{}))
	require.EqualValues(t, 3, count(t, ses, "tenant_members", bson.D{}))
	require.EqualValues(t, 1, count(t, ses, "tenants", bson.D{{Key: "name", Value: "Home"}}))
}

func count(t *testing.T, ses *mg.Session, coll string, filter bson.D) int64 {
	t.Helper()
	n, err := ses.Collection(coll).CountDocuments(context.Background(), filter)
	require.NoError(t, err)
	return n
}
