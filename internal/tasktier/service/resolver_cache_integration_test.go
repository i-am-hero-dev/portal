//go:build integration

package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/service"
)

// A request answers from the stored read, however old and with a push that was
// not read yet; the waiter's read is what changes the answer.
func TestActive_OnlyTheRefresherReadsTheFile(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	e.refresh()
	require.Equal(t, 1, e.repo.calls)

	e.repo.content, e.repo.sha = "tiers:\n  - name: newer\n", "b2"
	e.now = e.now.Add(24 * time.Hour)
	require.NoError(t, e.svc.RepoPushed(e.ctx, "acme/app", "b2"))
	before, err := e.reads.Get(e.ctx, e.pid)
	require.NoError(t, err)
	for _, ctx := range []context.Context{e.ctx, tasktier.WithRenderMemo(e.ctx)} {
		a, aerr := e.svc.Active(ctx, e.pid)
		require.NoError(t, aerr)
		assert.Equal(t, []string{"only"}, a.Set.Names())
	}
	after, err := e.reads.Get(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a request writes nothing")
	assert.Equal(t, 1, e.repo.calls)

	e.refresh()
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, []string{"newer"}, a.Set.Names())
	// the same head again: checked, the content is not fetched
	e.refresh()
	assert.Equal(t, 3, e.repo.calls)
	assert.Equal(t, 2, e.repo.reads)
}

// A repo that was never read has no say yet, but neither have the lower sets:
// the file could be stricter. A row of the repo before does not count.
func TestActive_ARepoNotReadYetIsBeingRead(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	reading := func(repo string) {
		t.Helper()
		a, err := e.svc.Active(e.ctx, e.pid)
		require.NoError(t, err)
		assert.True(t, a.Reading)
		assert.Equal(t, tasktier.SourceUnavailable, a.Source)
		assert.Equal(t, "repo "+repo, a.Label())
		assert.Empty(t, a.Set)
		assert.Contains(t, a.Explain(), "is being read for the first time")
	}
	reading("acme/app")
	e.refresh()
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.False(t, a.Reading)
	assert.Equal(t, []string{"only"}, a.Set.Names())

	*e.def, e.repo.content = "acme/other", ""
	reading("acme/other")
	row, err := e.reads.Get(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, "acme/app", row.Repo, "a request drops no row: it could be one the waiter just wrote")
	e.refresh()
	a, err = e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.False(t, a.Reading)
	assert.Equal(t, tasktier.SourceUser, a.Source, "read, and there is no file")
}

// A refresh of the old repo that listed the project before the change must not
// replace what the new repo's refresh stored.
func TestRefresh_OfTheOldRepoLeavesTheNewRow(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	old := []tasktier.RepoUse{{TenantID: "u1", ProjectID: e.pid, Repo: "acme/app"}}
	e.refresh()
	*e.def = "acme/other"
	e.refresh()
	calls := e.repo.calls
	require.NoError(t, e.fresh.RefreshRepo(e.ctx, old))
	row, err := e.reads.Get(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, "acme/other", row.Repo)
	assert.Equal(t, calls, e.repo.calls)
}

// Without the GitHub App nobody reads the file: the level is skipped, says
// nothing about reading, and a row that is there stays.
func TestActive_WithoutTheGitHubAppTheRepoLevelIsSkipped(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	e.refresh()
	svc, err := service.New(service.Config{Sets: e.sets, Reads: e.reads, Repos: e.repos, Logger: zap.NewNop()})
	require.NoError(t, err)
	for _, id := range []bson.ObjectID{e.pid, bson.NewObjectID()} {
		a, aerr := svc.Active(e.ctx, id)
		require.NoError(t, aerr)
		assert.False(t, a.Reading)
		assert.Equal(t, tasktier.SourceUser, a.Source)
	}
	_, err = e.reads.Get(e.ctx, e.pid)
	require.NoError(t, err)
}

// A webhook that comes late or twice names a head that is not the newest any
// more: it is waited for a few minutes and then forgotten.
func TestRefreshRepo_ALateWebhookIsForgotten(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	uses := []tasktier.RepoUse{{TenantID: "u1", ProjectID: e.pid, Repo: "acme/app"}}
	require.NoError(t, e.fresh.RefreshRepo(e.ctx, uses))

	require.NoError(t, e.svc.RepoPushed(e.ctx, "acme/app", "a0"))
	e.now = e.now.Add(4 * time.Minute)
	require.Error(t, e.fresh.RefreshRepo(e.ctx, uses))
	e.now = e.now.Add(2 * time.Minute)
	require.NoError(t, e.fresh.RefreshRepo(e.ctx, uses))
	row, err := e.reads.Get(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Empty(t, row.PushedSHA)
	assert.Equal(t, "a1", row.HeadSHA)
	assert.Equal(t, tasktier.ReadOK, row.State)
	assert.Equal(t, []string{"only"}, row.LastValid.Tiers.Names())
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
