//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// One endpoint per tenant, project and owner: a member neither sees, replaces nor
// removes another's.
func TestEndpointStorage_OnePerOwner(t *testing.T) {
	ses, bg := dockermongo.OwnDatabase(t), context.Background()
	coll := ses.Collection("run_endpoints")
	_, err := coll.Indexes().CreateOne(bg, mongo.IndexModel{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}}, Options: options.Index().SetUnique(true)})
	require.NoError(t, err)
	store := storage.NewEndpointStorage(ses)
	require.NoError(t, store.EnsureIndexes(bg), "the index of one endpoint per project gives way")

	pid := bson.NewObjectID()
	as := func(tid, who string) context.Context { return actor.WithOwner(tenant.Set(bg, tid), who) }
	put := func(tid, who, key string) {
		t.Helper()
		require.NoError(t, store.Put(as(tid, who), &model.Endpoint{TenantID: tid, OwnerID: who, ProjectID: pid, ProjectKey: "DEMO", KeyEnc: key, KeyLast4: key[len(key)-4:]}))
	}
	listed := func(tid, who, want string) {
		t.Helper()
		got, lerr := store.List(as(tid, who))
		require.NoError(t, lerr)
		require.Len(t, got, 1)
		assert.Equal(t, []string{"DEMO", want, want[len(want)-4:]}, []string{got[0].ProjectKey, got[0].KeyEnc, got[0].KeyLast4})
	}
	key := func(tid, who string) string {
		t.Helper()
		e, ferr := store.ForProject(bg, tid, who, pid)
		if ferr != nil {
			require.ErrorIs(t, ferr, storage.ErrNoEndpoint)
			return ""
		}
		return e.KeyEnc
	}
	put("team", "alice", "alice-key")
	listed("team", "alice", "alice-key")
	require.Empty(t, key("team", "bob"))
	require.Empty(t, key("other", "alice"), "another tenant")
	list, err := store.List(as("team", "bob"))
	require.NoError(t, err)
	require.Empty(t, list)
	put("team", "bob", "bob-key")
	assert.Equal(t, "alice-key", key("team", "alice"))
	assert.Equal(t, "bob-key", key("team", "bob"))
	require.NoError(t, store.Delete(as("team", "bob"), pid))
	assert.Empty(t, key("team", "bob"))
	assert.Equal(t, "alice-key", key("team", "alice"))
	listed("team", "alice", "alice-key")
	list, err = store.List(as("team", "bob"))
	require.NoError(t, err)
	assert.Empty(t, list, "removed")

	// An endpoint saved before shared tenants has no owner and is the tenant's person's.
	put("alice", "alice", "old-key")
	_, err = coll.UpdateOne(bg, bson.D{{Key: "tenantID", Value: "alice"}}, bson.D{{Key: "$unset", Value: bson.D{{Key: "ownerID", Value: ""}}}})
	require.NoError(t, err)
	require.Equal(t, "old-key", key("alice", "alice"))
	put("alice", "alice", "new-key")
	require.Equal(t, "new-key", key("alice", "alice"))
	n, err := coll.CountDocuments(bg, bson.D{{Key: "tenantID", Value: "alice"}})
	require.NoError(t, err)
	require.EqualValues(t, 1, n, "replaced, not added")
}
