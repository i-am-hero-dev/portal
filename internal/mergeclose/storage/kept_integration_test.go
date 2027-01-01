//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/internal/mergeclose/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// A task that is found again keeps its first time and its first text.
func TestKept(t *testing.T) {
	kept := storage.NewKept(dockermongo.OwnDatabase(t))
	first := time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.UTC)
	a, b := mergeclose.Found{TenantID: "u1", TaskID: "a", Key: "DEMO-1", Pulls: "#1 of acme/app"}, mergeclose.Found{TenantID: "u2", TaskID: "b", Key: "SHOP-1", Pulls: "#2 of acme/web"}
	require.NoError(t, kept.Keep(t.Context(), []mergeclose.Found{a}, first))
	require.NoError(t, kept.Keep(t.Context(), []mergeclose.Found{a, b}, first.Add(time.Hour)))
	all, err := kept.All(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []mergeclose.Noted{{Found: a, Since: first}, {Found: b, Since: first.Add(time.Hour)}}, all)
	for range 2 {
		require.NoError(t, kept.Drop(t.Context(), "a"))
	}
	all, err = kept.All(t.Context())
	require.NoError(t, err)
	assert.Len(t, all, 1)
}
