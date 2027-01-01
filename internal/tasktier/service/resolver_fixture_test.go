//go:build integration

package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/mocks"
	"iamhero.dev/internal/tasktier/service"
	"iamhero.dev/pkg/tenant"
)

// fakeRepo stands in for GitHub: the default branch of one repo.
type fakeRepo struct {
	sha     string
	content string // "" = no file
	err     error
	reads   int // calls that fetched content
	calls   int // every call: each one is a GitHub round trip
}

func (f *fakeRepo) ReadTierFile(_ context.Context, _, _, known string) (tasktier.FileRead, error) {
	f.calls++
	if f.err != nil {
		return tasktier.FileRead{}, f.err
	}
	if known != "" && known == f.sha {
		return tasktier.FileRead{HeadSHA: f.sha, Unchanged: true}, nil
	}
	f.reads++
	return tasktier.FileRead{HeadSHA: f.sha, Found: f.content != "", Content: []byte(f.content)}, nil
}

type repoMocks struct {
	*mocks.ProjectRepos
	*mocks.RepoBatch
}

// newRepoMocks gives every project the repo that def holds at the time of the call.
func newRepoMocks(t *testing.T, def *string) repoMocks {
	m := repoMocks{mocks.NewProjectRepos(t), mocks.NewRepoBatch(t)}
	m.ProjectRepos.EXPECT().ProjectRepo(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, bson.ObjectID) (string, error) { return *def, nil }).Maybe()
	m.RepoBatch.EXPECT().ProjectReposFor(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]string, error) {
			out := make(map[bson.ObjectID]string, len(ids))
			for _, id := range ids {
				out[id] = *def
			}
			return out, nil
		}).Maybe()
	return m
}

type env struct {
	svc   *service.Service
	fresh *service.Refresher // the waiter's side
	repo  *fakeRepo
	def   *string // the default repo of every project
	repos repoMocks
	now   time.Time
	ctx   context.Context
	pid   bson.ObjectID
	sets  setMocks
	reads readMocks
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{repo: &fakeRepo{sha: "a1"}, def: new(string), now: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC), pid: bson.NewObjectID()}
	e.ctx = tenant.Set(context.Background(), "u1")
	e.sets, e.reads, e.repos = newSetMocks(t), newReadMocks(t), newRepoMocks(t, e.def)
	clock := func() time.Time { return e.now }
	var err error
	e.svc, err = service.New(service.Config{Sets: e.sets, Reads: e.reads, RepoFiles: true, Repos: e.repos, Logger: zap.NewNop(), NowFunc: clock})
	require.NoError(t, err)
	e.fresh, err = service.NewRefresher(service.RefresherConfig{Reads: e.reads, Repos: e.repos, Files: e.repo, Logger: zap.NewNop(), NowFunc: clock})
	require.NoError(t, err)
	return e
}

// refresh is what the waiter does for the project; a failed read is in its row.
func (e *env) refresh(ids ...bson.ObjectID) {
	if len(ids) == 0 {
		ids = []bson.ObjectID{e.pid}
	}
	for _, id := range ids {
		_ = e.fresh.RefreshRepo(e.ctx, []tasktier.RepoUse{{TenantID: "u1", ProjectID: id, Repo: *e.def}})
	}
}

const goodFile = "tiers:\n  - name: only\n    describe: The repo's one tier.\n    automerge: true\n"
