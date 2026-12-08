//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestMongoStorage_TenantIsolationRevokeAndTouch(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_runners")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	u1 := tenant.Set(context.Background(), "u1")
	u2 := tenant.Set(context.Background(), "u2")

	r := &model.Runner{TenantID: "u1", Name: "mac", TokenHash: "h1", CreatedAt: utc.Now()}
	require.NoError(t, store.Create(u1, r))
	require.Error(t, store.Create(u1, &model.Runner{TenantID: "u1", TokenHash: "h1"}), "token hash is unique")

	// Folder removals (HERO-178): own tenant only, one entry per path, handed over once.
	require.Error(t, store.RequestRemove(u2, r.ID, model.RemoveRequest{Path: "/p"}), "another tenant cannot queue")
	require.NoError(t, store.RequestRemove(u1, r.ID, model.RemoveRequest{Path: "/p"}))
	require.NoError(t, store.RequestRemove(u1, r.ID, model.RemoveRequest{Path: "/p", Discard: true}))
	q, err := store.TakeRemove(context.Background(), r.ID)
	require.NoError(t, err)
	require.Equal(t, []model.RemoveRequest{{Path: "/p", Discard: true}}, q)
	q, err = store.TakeRemove(context.Background(), r.ID)
	require.NoError(t, err)
	require.Empty(t, q)

	got, err := store.FindActiveByHash(context.Background(), "h1")
	require.NoError(t, err)
	require.Equal(t, r.ID, got.ID)

	st := &model.Status{Version: "v1", MaxRuns: 2, Doctor: []model.Check{{Name: "disk", Level: model.CheckOK}}}
	require.NoError(t, store.Touch(context.Background(), r.ID, st, utc.Now()))
	list, err := store.FindByTenant(u1)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "v1", list[0].Status.Version)
	require.NotNil(t, list[0].LastSeenAt)

	list, err = store.FindByTenant(u2)
	require.NoError(t, err)
	require.Empty(t, list, "other tenant sees nothing")
	require.ErrorIs(t, store.Revoke(u2, r.ID, utc.Now()), runner.ErrNotFound)

	require.NoError(t, store.Revoke(u1, r.ID, utc.Now()))
	_, err = store.FindActiveByHash(context.Background(), "h1")
	require.ErrorIs(t, err, runner.ErrInvalidToken)
	require.ErrorIs(t, store.Touch(context.Background(), r.ID, st, utc.Now()), runner.ErrInvalidToken, "a hello after revoke does not bring it back")
}
