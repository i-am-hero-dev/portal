package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/apitoken/testutil"
	"iamhero.dev/pkg/tenant"
)

func newSvc(t *testing.T) (*service.Service, *testutil.MemStore) {
	t.Helper()
	store := testutil.NewMemStore()
	svc, err := service.New(store, zap.NewNop())
	require.NoError(t, err)
	return svc, store
}

func TestCreate_StoresOnlyHashAndAuthenticates(t *testing.T) {
	svc, store := newSvc(t)
	ctx := tenant.Set(context.Background(), "u1")

	tok, plain, err := svc.Create(ctx, &apitoken.CreateInput{Name: " laptop ", Scopes: []string{"tasks:read", "tasks:read"}, ActorType: "agent"})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(plain, "ihr_"))
	assert.Equal(t, "laptop", tok.Name)
	assert.Equal(t, []string{"tasks:read"}, tok.Scopes)
	assert.NotContains(t, store.Tokens[tok.ID].Hash, plain)
	assert.True(t, strings.HasPrefix(plain, tok.Prefix))

	got, err := svc.Authenticate(context.Background(), plain)
	require.NoError(t, err)
	assert.Equal(t, "u1", got.TenantID)
	assert.NotNil(t, store.Tokens[tok.ID].LastUsedAt)
}

func TestCreate_Validation(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := tenant.Set(context.Background(), "u1")
	cases := map[string]*apitoken.CreateInput{
		"no name":   {Scopes: []string{"tasks:read"}},
		"no scopes": {Name: "a"},
		"bad scope": {Name: "a", Scopes: []string{"billing:write"}},
		"bad actor": {Name: "a", Scopes: []string{"tasks:read"}, ActorType: "system"},
		"long name": {Name: strings.Repeat("n", 101), Scopes: []string{"tasks:read"}},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := svc.Create(ctx, in)
			require.Error(t, err)
		})
	}
}

func TestAuthenticate_RejectsRevokedUnknownAndForeign(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := tenant.Set(context.Background(), "u1")
	tok, plain, err := svc.Create(ctx, &apitoken.CreateInput{Name: "a", Scopes: []string{"tasks:write"}})
	require.NoError(t, err)

	_, err = svc.Authenticate(context.Background(), "ihr_doesnotexist")
	require.ErrorIs(t, err, apitoken.ErrInvalidToken)
	_, err = svc.Authenticate(context.Background(), "Bearer something")
	require.ErrorIs(t, err, apitoken.ErrInvalidToken)

	// Another user cannot revoke u1's token.
	require.Error(t, svc.Revoke(tenant.Set(context.Background(), "u2"), tok.ID.Hex()))

	require.NoError(t, svc.Revoke(ctx, tok.ID.Hex()))
	_, err = svc.Authenticate(context.Background(), plain)
	require.ErrorIs(t, err, apitoken.ErrInvalidToken)
}

// A token limited to "softhobby" is limited to the spelling the projects
// use, and two spellings of one area collapse into one entry.
func TestCreate_AreasUseTheProjectSpelling(t *testing.T) {
	svc, _ := newSvc(t)
	svc.SetAreaCanon(func(_ context.Context, a string) string {
		if strings.EqualFold(a, "softhobby") {
			return "SOFTHOBBY"
		}
		return a
	})
	ctx := tenant.Set(context.Background(), "u1")

	tok, _, err := svc.Create(ctx, &apitoken.CreateInput{Name: "agent", Scopes: []string{"tasks:read"}, Areas: []string{" softhobby", "Garden", "Softhobby"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"SOFTHOBBY", "Garden"}, tok.Areas)
}
