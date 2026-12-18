//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Rows written under tenant A are invisible and untouchable to tenant B in
// task_tier_user, task_tier_projects and task_tier_reads, and an empty tenant
// is refused by every method. Every other integration test runs under one
// tenant, so a missing tenant filter would pass them all.
func TestStorage_TenantIsolation(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_tasktier_tenants")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	sets, reads := storage.NewSetStorage(ses), storage.NewReadStorage(ses)
	a := tenant.Set(context.Background(), "tenant-a")
	b := tenant.Set(context.Background(), "tenant-b")
	require.NoError(t, sets.EnsureIndexes(a))
	require.NoError(t, reads.EnsureIndexes(a))

	pid := bson.NewObjectID() // the same project id under both tenants: only the tenant tells them apart
	mine := tasktier.Set{{Name: "mine", Describe: "A's tier."}}
	require.NoError(t, sets.PutUser(a, mine))
	require.NoError(t, sets.PutProjectSet(a, pid, mine))
	require.NoError(t, sets.SetGates(a, pid, true))
	require.NoError(t, reads.Put(a, &tasktier.RepoRead{TenantID: "tenant-a", ProjectID: pid, Repo: "o/r", HeadSHA: "a1", CheckedAt: utc.Now(), State: tasktier.ReadOK}))

	// B sees nothing.
	_, err = sets.User(b)
	assert.ErrorIs(t, err, tasktier.ErrNotFound)
	_, err = sets.Project(b, pid)
	assert.ErrorIs(t, err, tasktier.ErrNotFound)
	_, err = reads.Get(b, pid)
	assert.ErrorIs(t, err, tasktier.ErrNotFound)

	// B's edits and deletes change nothing of A's.
	require.NoError(t, sets.PutUser(b, tasktier.Set{{Name: "theirs", Describe: "B's tier."}}))
	require.NoError(t, sets.ClearProjectSet(b, pid))
	require.NoError(t, sets.SetGates(b, pid, false))
	require.NoError(t, sets.DeleteProject(b, pid))
	require.NoError(t, reads.Delete(b, pid))
	require.NoError(t, reads.Put(b, &tasktier.RepoRead{TenantID: "tenant-b", ProjectID: pid, Repo: "x/y", State: tasktier.ReadOK}))

	user, err := sets.User(a)
	require.NoError(t, err)
	assert.Equal(t, mine.Names(), user.Tiers.Names(), "B's user row is a separate row")
	row, err := sets.Project(a, pid)
	require.NoError(t, err)
	assert.Equal(t, mine.Names(), row.Tiers.Names(), "A's project set survived B's clear and delete")
	assert.True(t, row.Gates, "and B's gates write")
	read, err := reads.Get(a, pid)
	require.NoError(t, err)
	assert.Equal(t, "o/r", read.Repo, "A's cache row survived B's delete and put")
	_, err = sets.Project(b, pid)
	assert.ErrorIs(t, err, tasktier.ErrNotFound, "B's own project row was deleted, nothing was made for it")

	// An empty tenant is refused everywhere; nothing is read or written.
	none := context.Background()
	_, err = sets.User(none)
	require.Error(t, err)
	_, err = sets.CreateUserIfAbsent(none, mine)
	require.Error(t, err)
	require.Error(t, sets.PutUser(none, mine))
	_, err = sets.Project(none, pid)
	require.Error(t, err)
	require.Error(t, sets.PutProjectSet(none, pid, mine))
	require.Error(t, sets.ClearProjectSet(none, pid))
	require.Error(t, sets.DeleteProject(none, pid))
	require.Error(t, sets.SetGates(none, pid, false))
	_, err = reads.Get(none, pid)
	require.Error(t, err)
	require.Error(t, reads.Put(none, &tasktier.RepoRead{ProjectID: pid, Repo: "z/z"}))
	require.Error(t, reads.Delete(none, pid))
	row, err = sets.Project(a, pid)
	require.NoError(t, err)
	assert.True(t, row.Gates, "A's row is as it was")
}

// A push names a repo, not a tenant: Invalidate zeroes checkedAt of every
// tenant's rows of that repo, and touches nothing else.
func TestReadStorage_InvalidateIsByRepoAcrossTenants(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_tasktier_invalidate")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	reads := storage.NewReadStorage(ses)
	a, b := tenant.Set(context.Background(), "tenant-a"), tenant.Set(context.Background(), "tenant-b")
	pid := bson.NewObjectID()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	require.NoError(t, reads.Put(a, &tasktier.RepoRead{TenantID: "tenant-a", ProjectID: pid, Repo: "o/r", HeadSHA: "a1", CheckedAt: now, State: tasktier.ReadOK}))
	require.NoError(t, reads.Put(b, &tasktier.RepoRead{TenantID: "tenant-b", ProjectID: pid, Repo: "o/other", HeadSHA: "b1", CheckedAt: now, State: tasktier.ReadOK}))

	require.NoError(t, reads.Invalidate(context.Background(), "o/r"))
	ra, err := reads.Get(a, pid)
	require.NoError(t, err)
	assert.True(t, ra.CheckedAt.IsZero(), "the pushed repo is stale")
	assert.Equal(t, "a1", ra.HeadSHA, "only checkedAt changes")
	rb, err := reads.Get(b, pid)
	require.NoError(t, err)
	assert.True(t, rb.CheckedAt.Equal(now), "another repo is untouched")
}
