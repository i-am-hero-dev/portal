//go:build integration

package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

type projects map[string][]*projectmodel.Project // tenant -> projects

func (p projects) List(ctx context.Context) ([]*projectmodel.Project, error) {
	return p[tenant.MustGet(ctx)], nil
}

func TestEndpoints_EncryptedPerTenantProject(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_endpoints")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewEndpointStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	hero := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	ps := projects{"alice": {hero}, "bob": {{ID: bson.NewObjectID(), Key: "BOB"}}}
	e := service.NewEndpoints(store, ps, testKeys(t))
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")

	require.Error(t, e.Set(alice, "HERO", "http://cerber.example.com", "ck-1234567890"), "https only")
	require.Error(t, e.Set(bob, "HERO", "https://cerber.example.com", "ck-1234567890"), "bob has no project HERO")
	require.NoError(t, e.Set(alice, "hero", "https://cerber.example.com/", "ck-1234567890"))

	list, err := e.List(alice)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "7890", list[0].KeyLast4)
	require.NotContains(t, list[0].KeyEnc, "ck-1234567890", "stored encrypted")

	base, key, ok, err := e.Resolve(context.Background(), "alice", hero.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "https://cerber.example.com", base)
	require.Equal(t, "ck-1234567890", key)
	_, _, ok, err = e.Resolve(context.Background(), "bob", hero.ID)
	require.NoError(t, err)
	require.False(t, ok, "another tenant gets nothing")

	require.NoError(t, e.Clear(alice, "HERO"))
	_, _, ok, err = e.Resolve(context.Background(), "alice", hero.ID)
	require.NoError(t, err)
	require.False(t, ok)
}

func testKeys(t *testing.T) *crypto.Keyring {
	t.Helper()
	k, err := crypto.NewKeyring("k1", []byte("01234567890123456789012345678901"), nil)
	require.NoError(t, err)
	return k
}
