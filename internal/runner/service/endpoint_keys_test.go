package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/tenant"
)

// keptEndpoints is a mock of the endpoint store that keeps what is put, by tenant and
// owner. As the storage does, it writes, lists and deletes for those of the context.
func keptEndpoints(t *testing.T) (*svcmocks.EndpointStore, map[string]*model.Endpoint) {
	t.Helper()
	store, kept := svcmocks.NewEndpointStore(t), map[string]*model.Endpoint{}
	of := func(ctx context.Context) string {
		return tenant.MustGet(ctx) + "/" + actor.OwnerOr(ctx, tenant.MustGet(ctx))
	}
	store.EXPECT().Put(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, e *model.Endpoint) error {
		require.Equal(t, e.TenantID+"/"+e.OwnerID, of(ctx))
		kept[e.TenantID+"/"+e.OwnerID] = e
		return nil
	}).Maybe()
	store.EXPECT().ForProject(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, tenantID, ownerID string, id bson.ObjectID) (*model.Endpoint, error) {
			if e := kept[tenantID+"/"+ownerID]; e != nil && e.ProjectID == id {
				return e, nil
			}
			return nil, storage.ErrNoEndpoint
		}).Maybe()
	store.EXPECT().List(mock.Anything).RunAndReturn(func(ctx context.Context) ([]*model.Endpoint, error) {
		if e := kept[of(ctx)]; e != nil {
			return []*model.Endpoint{e}, nil
		}
		return []*model.Endpoint{}, nil
	}).Maybe()
	store.EXPECT().Delete(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) error {
		if e := kept[of(ctx)]; e != nil && e.ProjectID == id {
			delete(kept, of(ctx))
		}
		return nil
	}).Maybe()
	return store, kept
}

// projectsOf lists the projects of the tenant in ctx.
func projectsOf(t *testing.T, of map[string][]*projectmodel.Project) *svcmocks.Projects {
	t.Helper()
	m := svcmocks.NewProjects(t)
	m.EXPECT().List(mock.Anything).RunAndReturn(func(ctx context.Context) ([]*projectmodel.Project, error) {
		return of[tenant.MustGet(ctx)], nil
	})
	return m
}

func TestEndpoints_EncryptedPerTenantProject(t *testing.T) {
	store, kept := keptEndpoints(t)
	hero := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	e := service.NewEndpoints(store, projectsOf(t, map[string][]*projectmodel.Project{"alice": {hero}, "bob": {{ID: bson.NewObjectID(), Key: "BOB"}}}), testKeys(t))
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")

	require.Error(t, e.Set(alice, "HERO", "http://gateway.example.com", "ck-1234567890"), "https only")
	require.Error(t, e.Set(bob, "HERO", "https://gateway.example.com", "ck-1234567890"), "bob has no project HERO")
	require.Empty(t, kept)
	require.NoError(t, e.Set(alice, "hero", "https://gateway.example.com/", "ck-1234567890"))

	saved := kept["alice/alice"]
	require.NotNil(t, saved)
	require.Equal(t, hero.ID, saved.ProjectID)
	require.Equal(t, "HERO", saved.ProjectKey)
	require.Equal(t, "7890", saved.KeyLast4)
	require.NotContains(t, saved.KeyEnc, "ck-1234567890", "stored encrypted")
	list, err := e.List(alice)
	require.NoError(t, err)
	require.Equal(t, []*model.Endpoint{saved}, list)

	base, key, ok, err := e.Resolve(context.Background(), "alice", "alice", hero.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "https://gateway.example.com", base)
	require.Equal(t, "ck-1234567890", key)
	_, _, ok, err = e.Resolve(context.Background(), "bob", "bob", hero.ID)
	require.NoError(t, err)
	require.False(t, ok, "another tenant gets nothing")

	require.NoError(t, e.Clear(alice, "HERO"))
	_, _, ok, err = e.Resolve(context.Background(), "alice", "alice", hero.ID)
	require.NoError(t, err)
	require.False(t, ok)
}

// In a shared tenant a model key is its owner's: it is stored as theirs and sealed
// for them, so it opens for their runs only. Another member neither sees, replaces nor
// removes it.
func TestEndpoints_InASharedTenantTheKeyIsItsOwners(t *testing.T) {
	store, kept := keptEndpoints(t)
	demo := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	e := service.NewEndpoints(store, projectsOf(t, map[string][]*projectmodel.Project{"team": {demo}, "alice": {demo}}), testKeys(t))
	bg := context.Background()
	as := func(tid, who string) context.Context { return actor.WithOwner(tenant.Set(bg, tid), who) }
	key := func(tid, who string) string {
		t.Helper()
		_, k, _, rerr := e.Resolve(bg, tid, who, demo.ID)
		require.NoError(t, rerr)
		return k
	}
	require.NoError(t, e.Set(as("team", "alice"), "DEMO", "https://gateway.example.com", "alice-key-1"))
	require.Empty(t, key("team", "bob"), "bob's run does not get alice's key")
	list, err := e.List(as("team", "bob"))
	require.NoError(t, err)
	require.Empty(t, list)
	require.NoError(t, e.Set(as("team", "bob"), "DEMO", "https://gateway.example.com", "bob-key-12"))
	require.Equal(t, "alice-key-1", key("team", "alice"))
	require.Equal(t, "bob-key-12", key("team", "bob"))
	list, err = e.List(as("team", "bob"))
	require.NoError(t, err)
	require.Equal(t, []*model.Endpoint{kept["team/bob"]}, list)
	require.NoError(t, e.Clear(as("team", "bob"), "DEMO"))
	require.Empty(t, key("team", "bob"))
	require.Equal(t, "alice-key-1", key("team", "alice"))
	// A key copied to another member's row does not open.
	kept["team/carol"] = kept["team/alice"]
	_, _, _, err = e.Resolve(bg, "team", "carol", demo.ID)
	require.Error(t, err)

	// An endpoint saved before shared tenants has no owner and still opens.
	require.NoError(t, e.Set(as("alice", "alice"), "DEMO", "https://gateway.example.com", "old-key-123"))
	kept["alice/alice"].OwnerID = ""
	require.Equal(t, "old-key-123", key("alice", "alice"))
}

func testKeys(t *testing.T) *crypto.Keyring {
	t.Helper()
	k, err := crypto.NewKeyring("k1", []byte("01234567890123456789012345678901"), nil)
	require.NoError(t, err)
	return k
}
