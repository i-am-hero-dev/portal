//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// Only a confirmed repo of a shared tenant with one member gets that member.
func TestRepoAddedBy(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()
	up := func() { require.NoError(t, migrations.RepoAddedBy(ses, zap.NewNop()).Up(ctx)) }
	up()

	alice, bob, alone, both := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err := ses.Collection("tenants").InsertMany(ctx, []any{
		bson.M{"_id": alone, "personal": false}, bson.M{"_id": both, "personal": false}, bson.M{"_id": alice, "personal": true},
	})
	require.NoError(t, err)
	_, err = ses.Collection("tenant_members").InsertMany(ctx, []any{
		bson.M{"tenantID": alone, "userID": alice}, bson.M{"tenantID": both, "userID": alice}, bson.M{"tenantID": both, "userID": bob}, bson.M{"tenantID": alice, "userID": alice},
	})
	require.NoError(t, err)
	_, err = ses.Collection("agent_routes").InsertMany(ctx, []any{
		bson.M{"_id": "alone", "tenantID": alone.Hex(), "kind": "git_remote"},
		bson.M{"_id": "alone, noted", "tenantID": alone.Hex(), "kind": "git_remote", "addedBy": "carol"},
		bson.M{"_id": "alone, proposed", "tenantID": alone.Hex(), "kind": "git_remote", "status": "pending"},
		bson.M{"_id": "alone, folder", "tenantID": alone.Hex(), "kind": "cwd_prefix"},
		bson.M{"_id": "both", "tenantID": both.Hex(), "kind": "git_remote"},
		bson.M{"_id": "personal", "tenantID": alice.Hex(), "kind": "git_remote"},
	})
	require.NoError(t, err)
	up()
	up()

	cur, err := ses.Collection("agent_routes").Find(ctx, bson.D{{Key: "addedBy", Value: bson.D{{Key: "$exists", Value: true}}}})
	require.NoError(t, err)
	var rows []struct {
		ID      string `bson:"_id"`
		AddedBy string `bson:"addedBy"`
	}
	require.NoError(t, cur.All(ctx, &rows))
	got := map[string]string{}
	for _, r := range rows {
		got[r.ID] = r.AddedBy
	}
	assert.Equal(t, map[string]string{"alone": alice.Hex(), "alone, noted": "carol"}, got)
}
