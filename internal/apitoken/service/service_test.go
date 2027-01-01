package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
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
	// The limits count letters: a Cyrillic letter is two bytes.
	_, _, err := svc.Create(ctx, &apitoken.CreateInput{Name: strings.Repeat("ї", 100), Scopes: []string{"tasks:read"}, Areas: []string{strings.Repeat("ї", 60)}})
	require.NoError(t, err)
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

// A token limited to "garage" is limited to the spelling the projects
// use, and two spellings of one area collapse into one entry.
func TestCreate_AreasUseTheProjectSpelling(t *testing.T) {
	svc, _ := newSvc(t)
	svc.SetAreaCanon(func(_ context.Context, a string) string {
		if strings.EqualFold(a, "garage") {
			return "GARAGE"
		}
		return a
	})
	ctx := tenant.Set(context.Background(), "u1")

	tok, _, err := svc.Create(ctx, &apitoken.CreateInput{Name: "agent", Scopes: []string{"tasks:read"}, Areas: []string{" garage", "Garden", "Garage"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"GARAGE", "Garden"}, tok.Areas)
}

// The right to decide releases is asked for by name and needs the write scope.
func TestCreate_ReleaseScope(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := tenant.Set(context.Background(), "u1")
	tok, _, err := svc.Create(ctx, &apitoken.CreateInput{Name: "deploy", Scopes: []string{"tasks:write", "releases:write"}})
	require.NoError(t, err)
	assert.True(t, tok.HasScope("releases:write"))
	tok, _, err = svc.Create(ctx, &apitoken.CreateInput{Name: "laptop", Scopes: []string{"tasks:read", "tasks:write"}})
	require.NoError(t, err)
	assert.False(t, tok.HasScope("releases:write"))
	_, _, err = svc.Create(ctx, &apitoken.CreateInput{Name: "x", Scopes: []string{"tasks:read", "releases:write"}})
	require.ErrorIs(t, err, apitoken.ErrReleasesNeedWrite)
}

// A role stands in place of scopes; what only a role gives cannot be ticked.
func TestCreate_Role(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := tenant.Set(context.Background(), "u1")
	tok, _, err := svc.Create(ctx, &apitoken.CreateInput{Name: "manager", Role: model.KeyProjectManager})
	require.NoError(t, err)
	assert.Equal(t, model.KeyProjectManager, tok.Role)
	assert.True(t, tok.HasScope(model.ScopeOrchestratorManage))
	for _, tc := range []struct {
		in   apitoken.CreateInput
		want error
	}{
		{apitoken.CreateInput{Role: model.KeyFinance}, apitoken.ErrInvalidRole},
		{apitoken.CreateInput{Role: model.KeyProductOwner}, apitoken.ErrInvalidRole},
		{apitoken.CreateInput{Role: "gardener"}, apitoken.ErrInvalidRole},
		{apitoken.CreateInput{Role: model.KeyExecutor, Scopes: []string{"tasks:read"}}, apitoken.ErrRoleAndScopes},
		{apitoken.CreateInput{Role: model.KeyProjectManager, Areas: []string{"Garden"}}, apitoken.ErrManagerNeedsAll},
		{apitoken.CreateInput{Scopes: []string{"tasks:write", model.ScopeOrchestratorManage}}, apitoken.ErrInvalidScope},
		{apitoken.CreateInput{Scopes: []string{model.ScopeReviewsWrite}}, apitoken.ErrInvalidScope},
	} {
		tc.in.Name = "x"
		_, _, err := svc.Create(ctx, &tc.in)
		require.ErrorIs(t, err, tc.want, tc.in)
	}
}

// The kind of a run decides its role, and no run manages the orchestrator.
func TestMint_RoleOfARun(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()
	work, _, err := svc.MintRun(ctx, &apitoken.RunTokenInput{TenantID: "u1", RunID: "r1", TaskID: "t", TaskKey: "DEMO-1"})
	require.NoError(t, err)
	review, _, err := svc.MintRun(ctx, &apitoken.RunTokenInput{TenantID: "u1", RunID: "r2", TaskID: "t", TaskKey: "DEMO-1", ReviewKeys: []string{"DEMO-1"}})
	require.NoError(t, err)
	orch, _, err := svc.MintOrchestrator(ctx, &apitoken.OrchestratorTokenInput{TenantID: "u1", UserID: "alice", RunID: "r3", ProjectID: "p", ProjectKey: "DEMO"})
	require.NoError(t, err)
	for plain, want := range map[string]string{work: model.KeyExecutor, review: model.KeyTechnicalLead, orch: model.KeyDispatcher} {
		tok, err := svc.Authenticate(ctx, plain)
		require.NoError(t, err)
		assert.Equal(t, want, tok.Role)
		assert.False(t, tok.HasScope(model.ScopeOrchestratorManage), want)
		assert.Equal(t, want == model.KeyDispatcher, tok.HasScope(model.ScopeReleasesWrite), want)
	}
}
