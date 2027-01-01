//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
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
	ses := c.Session("test_tasktier_tenants")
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
	require.NoError(t, first(reads.Replace(a, nil, &tasktier.RepoRead{TenantID: "tenant-a", ProjectID: pid, Repo: "o/r", HeadSHA: "a1", CheckedAt: utc.Now(), State: tasktier.ReadOK})))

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
	require.NoError(t, first(reads.Replace(b, nil, &tasktier.RepoRead{TenantID: "tenant-b", ProjectID: pid, Repo: "x/y", State: tasktier.ReadOK})))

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
	_, err = reads.Replace(none, nil, &tasktier.RepoRead{ProjectID: pid, Repo: "z/z"})
	require.Error(t, err)
	_, err = reads.Replace(none, &tasktier.RepoRead{}, &tasktier.RepoRead{ProjectID: pid, Repo: "z/z"})
	require.Error(t, err)
	require.Error(t, reads.Delete(none, pid))
	row, err = sets.Project(a, pid)
	require.NoError(t, err)
	assert.True(t, row.Gates, "A's row is as it was")
	require.NoError(t, reads.Delete(a, pid))
	_, err = reads.Get(a, pid)
	assert.ErrorIs(t, err, tasktier.ErrNotFound, "its own cached read goes")
}

// first fails when the row was not stored.
func first(stored bool, err error) error {
	if err == nil && !stored {
		return errors.New("not stored")
	}
	return err
}

func newReads(t *testing.T) *storage.ReadStorage {
	t.Helper()
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_tasktier_reads")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	reads := storage.NewReadStorage(ses)
	require.NoError(t, reads.EnsureIndexes(context.Background()))
	return reads
}

// A push names a repo, not a tenant: MarkPushed notes the new head on every
// tenant's rows of that repo, and touches nothing else.
func TestReadStorage_MarkPushedIsByRepoAcrossTenants(t *testing.T) {
	reads := newReads(t)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	pid := bson.NewObjectID()
	want := map[string]string{"tenant-a": "p1", "tenant-b": "p1", "tenant-c": ""}
	for id, repo := range map[string]string{"tenant-a": "o/r", "tenant-b": "o/r", "tenant-c": "o/other"} {
		require.NoError(t, first(reads.Replace(tenant.Set(context.Background(), id), nil,
			&tasktier.RepoRead{TenantID: id, ProjectID: pid, Repo: repo, HeadSHA: "a1", CheckedAt: now, State: tasktier.ReadOK})))
	}
	require.NoError(t, reads.MarkPushed(context.Background(), "o/r", "p1", now))
	for id, sha := range want {
		row, err := reads.Get(tenant.Set(context.Background(), id), pid)
		require.NoError(t, err)
		assert.Equal(t, sha, row.PushedSHA, id)
		assert.Equal(t, "a1", row.HeadSHA, id)
		assert.True(t, row.CheckedAt.Equal(now), id)
	}
}

// A read is stored only over the row it started from.
func TestReadStorage_ReplaceRefusesAnOvertakenRead(t *testing.T) {
	reads := newReads(t)
	ctx := tenant.Set(context.Background(), "tenant-a")
	pid := bson.NewObjectID()
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	row := func(sha string, at time.Time) *tasktier.RepoRead {
		return &tasktier.RepoRead{TenantID: "tenant-a", ProjectID: pid, Repo: "o/r", HeadSHA: sha, CheckedAt: at, State: tasktier.ReadOK}
	}
	replace := func(old, r *tasktier.RepoRead) bool {
		ok, err := reads.Replace(ctx, old, r)
		require.NoError(t, err)
		return ok
	}
	assert.False(t, replace(row("a", at), row("b", at)), "nothing is there to replace, and nothing is made")
	assert.True(t, replace(nil, row("a", time.Time{})), "a row without a time, as earlier versions left it")
	assert.False(t, replace(nil, row("b", at)), "somebody was first")
	old, err := reads.Get(ctx, pid)
	require.NoError(t, err)
	assert.True(t, replace(old, row("b", at)))
	assert.False(t, replace(old, row("c", at.Add(time.Minute))), "another read was stored since")

	old, err = reads.Get(ctx, pid)
	require.NoError(t, err)
	require.NoError(t, reads.MarkPushed(ctx, "o/r", "p1", at))
	assert.False(t, replace(old, row("c", at.Add(time.Minute))), "a push arrived since")
	old, err = reads.Get(ctx, pid)
	require.NoError(t, err)
	assert.Equal(t, "b", old.HeadSHA)
	assert.Equal(t, "p1", old.PushedSHA)
	assert.True(t, replace(old, row("p1", at.Add(time.Minute))))
}
