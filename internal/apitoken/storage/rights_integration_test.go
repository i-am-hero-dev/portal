//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestMongo_KeyRights(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, container.Stop()) })
	ses := container.Session("token_rights")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { assert.NoError(t, ses.Client().Disconnect(context.Background())) })
	s := storage.NewMongoStorage(ses)
	ctx := tenant.Set(context.Background(), "alice")
	manager := &model.Token{TenantID: "alice", Name: "k", Hash: "h1", Role: model.KeyProjectManager, Scopes: model.RoleScopes(model.KeyProjectManager), CreatedAt: utc.Now()}
	plain := &model.Token{TenantID: "alice", Name: "k", Hash: "h2", Scopes: []string{model.ScopeTasksWrite}, CreatedAt: utc.Now()}
	require.NoError(t, s.Create(ctx, manager))
	require.NoError(t, s.Create(ctx, plain))
	require.NoError(t, s.Revoke(ctx, manager.ID, utc.Now()))

	got, err := s.KeyRights(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string]model.Rights{manager.ID.Hex(): {Role: "Project manager"}, plain.ID.Hex(): {Works: true, Reviews: true}}, got)
	_, err = s.KeyRights(context.Background())
	assert.Error(t, err, "without a tenant nothing is read")
}
