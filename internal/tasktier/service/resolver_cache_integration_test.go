//go:build integration

package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
)

func TestActive_CacheTTLInvalidateAndRepoChange(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	_, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, 1, e.repo.reads)

	e.repo.content, e.repo.sha = "tiers:\n  - name: newer\n", "b2"
	e.now = e.now.Add(5 * time.Minute)
	a, _ := e.svc.Active(e.ctx, e.pid)
	assert.Equal(t, []string{"only"}, a.Set.Names(), "within the TTL no read")

	require.NoError(t, e.svc.RepoPushed(e.ctx, "acme/app"))
	a, _ = e.svc.Active(e.ctx, e.pid)
	assert.Equal(t, []string{"newer"}, a.Set.Names(), "a push forces a re-read")

	// the same head after the TTL: checked, content not fetched again
	e.now = e.now.Add(11 * time.Minute)
	_, _ = e.svc.Active(e.ctx, e.pid)
	assert.Equal(t, 2, e.repo.reads)

	// another default repo drops the old cache; its missing file means user set
	*e.def, e.repo.content = "acme/other", ""
	a, err = e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUser, a.Source)
	_, err = e.reads.Get(e.ctx, e.pid)
	require.NoError(t, err)
}

func TestActive_NoTenantIsRefused(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.Active(context.Background(), e.pid)
	require.Error(t, err)
}

func TestGates_StoredNotEnforced(t *testing.T) {
	e := newEnv(t)
	a, _ := e.svc.Active(e.ctx, e.pid)
	assert.False(t, a.Gates)
	require.NoError(t, e.svc.SetGates(e.ctx, e.pid, true))
	a, _ = e.svc.Active(e.ctx, e.pid)
	assert.True(t, a.Gates)
	require.NoError(t, e.svc.ClearProject(e.ctx, e.pid))
	a, _ = e.svc.Active(e.ctx, e.pid)
	assert.True(t, a.Gates, "clearing the set keeps the switch")
}
