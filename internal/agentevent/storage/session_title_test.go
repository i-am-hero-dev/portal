//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// Claude Code's name follows the hook; the owner's title wins and is not
// overwritten by later names; reset brings the name back; another tenant
// cannot rename.
func TestMongoStorage_SessionNameAndTitle(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agent_title")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "u1")
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	apply := func(name string) {
		t.Helper()
		require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", Name: name, At: now}))
	}
	get := func() *model.Session {
		t.Helper()
		s, err := store.FindSession(ctx, "s1")
		require.NoError(t, err)
		return s
	}

	apply("Fix login")
	assert.Equal(t, "Fix login", get().DisplayName())
	apply("")
	assert.Equal(t, "Fix login", get().Name, "an event without a name keeps it")

	require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "s1", DeliveryProblem: "does not open", At: now}))
	assert.Equal(t, "does not open", get().DeliveryProblem)
	apply("")
	assert.Empty(t, get().DeliveryProblem, "the next event without a problem clears it")

	require.NoError(t, store.SetTitle(ctx, "s1", "Login bug"))
	apply("Refactor auth")
	s := get()
	assert.Equal(t, "Login bug", s.DisplayName(), "a later auto name does not replace the owner's title")
	assert.Equal(t, "Refactor auth", s.Name)

	require.NoError(t, store.SetTitle(ctx, "s1", ""))
	assert.Equal(t, "Refactor auth", get().DisplayName(), "reset shows the auto name again")

	other := tenant.Set(context.Background(), "u2")
	assert.ErrorIs(t, store.SetTitle(other, "s1", "x"), agentevent.ErrSessionNotFound)
}
