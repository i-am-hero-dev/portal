//go:build integration

package gtd

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// TestTagHoldStorage_HoldResumeAndTenantIsolation checks that holding is
// idempotent, resuming deletes the hold, and tenants never see each other's.
func TestTagHoldStorage_HoldResumeAndTenantIsolation(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_tag_holds")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	s := NewTagHoldMongoStorage(ses)
	require.NoError(t, s.EnsureIndexes(context.Background()))
	a := tenant.Set(context.Background(), "tenant-a")
	b := tenant.Set(context.Background(), "tenant-b")

	require.NoError(t, s.SetHold(a, "office", true))
	require.NoError(t, s.SetHold(a, "office", true), "holding twice is idempotent")
	require.NoError(t, s.SetHold(a, "errands/hardware", true))

	held, err := s.OnHold(a)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"office", "errands/hardware"}, held)

	other, err := s.OnHold(b)
	require.NoError(t, err)
	assert.Empty(t, other)

	require.NoError(t, s.SetHold(a, "office", false))
	require.NoError(t, s.SetHold(a, "office", false), "resuming twice is idempotent")
	held, err = s.OnHold(a)
	require.NoError(t, err)
	assert.Equal(t, []string{"errands/hardware"}, held)
}
