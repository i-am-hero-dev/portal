package vault_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/vault"
	"iamhero.dev/internal/vault/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const testKeys = "k2:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=,k1:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

func testKeyring(t *testing.T) *vault.Keyring {
	t.Helper()
	keys, err := vault.ParseKeyring(testKeys)
	require.NoError(t, err)
	return keys
}

func newService(t *testing.T) (*vault.Service, *mocks.Storage) {
	t.Helper()
	st := mocks.NewStorage(t)
	return vault.New(st, testKeyring(t), audit.NewNoOpService()), st
}

// in matches a context scoped to tenantID.
func in(tenantID string) interface{} {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == tenantID })
}

func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

// onlineVault is a vault that has enrolled and has just sent a heartbeat.
func onlineVault(tenantID, name string) *vault.Vault {
	return &vault.Vault{
		ID: bson.NewObjectID(), TenantID: tenantID, Name: name,
		BaseURL: "https://files." + name + ".test",
		Beat:    &vault.Heartbeat{At: utc.Now(), Healthy: true},
	}
}

// capture copies the inserted vault, so a later read can return it.
func capture(into *vault.Vault) func(context.Context, *vault.Vault) {
	return func(_ context.Context, v *vault.Vault) { *into = *v }
}

// expectCreate expects Service.Create; the returned vault is filled with the one it inserts.
func expectCreate(st *mocks.Storage, tenantID, name string) *vault.Vault {
	created := &vault.Vault{}
	named := func(v *vault.Vault) bool { return v.TenantID == tenantID && v.Name == name && !v.ID.IsZero() }
	its := func(id bson.ObjectID) bool { return id == created.ID }
	st.EXPECT().Insert(in(tenantID), mock.MatchedBy(named)).Run(capture(created)).Return(nil).Once()
	st.EXPECT().ByName(in(tenantID), name).Return(created, nil).Once()
	st.EXPECT().SetEnrollCode(in(tenantID), mock.MatchedBy(its), mock.Anything, mock.Anything).Return(nil).Once()
	return created
}

func kindOf(err error) errx.Kind {
	var e *errx.Error
	if errors.As(err, &e) {
		return e.Kind()
	}
	return -1
}
