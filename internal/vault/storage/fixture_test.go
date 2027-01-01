//go:build integration

package storage_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestMain(m *testing.M) {
	code := m.Run()
	dockermongo.StopShared()
	os.Exit(code)
}

// newStore is the store on the database the package's tests share; each keeps to its own tenants.
func newStore(t *testing.T) *vault.Store {
	t.Helper()
	st := vault.NewStore(dockermongo.PackageDatabase(t).Collection("vaults"))
	require.NoError(t, st.EnsureIndexes(context.Background()))
	return st
}

func newService(t *testing.T, st *vault.Store) *vault.Service {
	t.Helper()
	keys, err := vault.ParseKeyring("k1:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	require.NoError(t, err)
	return vault.New(st, keys, audit.NewNoOpService())
}

// tenantOf is a tenant of this test only.
func tenantOf(t *testing.T, suffix string) (string, context.Context) {
	t.Helper()
	id := t.Name() + "-" + suffix
	return id, tenant.Set(context.Background(), id)
}

func insert(t *testing.T, st *vault.Store, ctx context.Context, name string) *vault.Vault {
	t.Helper()
	v := &vault.Vault{ID: bson.NewObjectID(), TenantID: tenant.MustGet(ctx), Name: name, CreatedAt: utc.Now()}
	require.NoError(t, st.Insert(ctx, v))
	return v
}

// online creates a vault of ctx's tenant, enrols it and sends one heartbeat.
func online(t *testing.T, s *vault.Service, ctx context.Context, name string) {
	t.Helper()
	_, code, err := s.Create(ctx, name)
	require.NoError(t, err)
	en, err := s.Enroll(context.Background(), code)
	require.NoError(t, err)
	_, err = s.Heartbeat(context.Background(), en.Token, vault.BeatIn{BaseURL: "https://files." + name + ".test", Healthy: true})
	require.NoError(t, err)
}
