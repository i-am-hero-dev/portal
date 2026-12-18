package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type memStore map[string]*model.Delivery // tenant/taskID

func (m memStore) Find(ctx context.Context, id bson.ObjectID) (*model.Delivery, error) {
	if d, ok := m[tenant.MustGet(ctx)+id.Hex()]; ok {
		c := *d
		return &c, nil
	}
	return nil, delivery.ErrNotFound
}

func (m memStore) ByTasks(ctx context.Context, ids []bson.ObjectID) ([]model.Delivery, error) {
	var out []model.Delivery
	for _, id := range ids {
		if d, ok := m[tenant.MustGet(ctx)+id.Hex()]; ok {
			out = append(out, *d)
		}
	}
	return out, nil
}

func (m memStore) WithCommits(ctx context.Context, shas []string) ([]model.Delivery, error) {
	var out []model.Delivery
	for k, d := range m {
		if k[:len(tenant.MustGet(ctx))] != tenant.MustGet(ctx) {
			continue
		}
		for _, s := range shas {
			if d.HasCommit(s) {
				out = append(out, *d)
				break
			}
		}
	}
	return out, nil
}

func (m memStore) Save(ctx context.Context, d *model.Delivery) error {
	m[tenant.MustGet(ctx)+d.TaskID.Hex()] = d
	return nil
}

type routes []eventmodel.Route

func (r routes) RoutesByRemote(_ context.Context, remote string) ([]eventmodel.Route, error) {
	var out []eventmodel.Route
	for i := range r {
		if r[i].Pattern == remote {
			out = append(out, r[i])
		}
	}
	return out, nil
}

// installs maps an installation to the tenants bound to it.
type installs map[int64][]string

func (m installs) Tenants(_ context.Context, id int64) ([]string, error) { return m[id], nil }

// heroInstall is the installation the tests' tenant u1 is bound to.
const heroInstall = 7

type tasks map[string]*taskmodel.Task // tenant/key

func (t tasks) FindByKey(ctx context.Context, key string) (*taskmodel.Task, error) {
	if x, ok := t[tenant.MustGet(ctx)+"/"+key]; ok {
		return x, nil
	}
	return nil, errx.NotFound("task not found")
}

// brokenTasks fails every lookup the way a Mongo outage does.
type brokenTasks struct{}

func (brokenTasks) FindByKey(context.Context, string) (*taskmodel.Task, error) {
	return nil, errors.New("connection reset")
}

func TestService_Push_StorageErrorIsReturned(t *testing.T) {
	proj := bson.NewObjectID()
	svc, err := New(Config{
		Storage: memStore{}, Logger: zap.NewNop(), Tasks: brokenTasks{}, Installs: installs{heroInstall: {"u1"}},
		Routes: routes{{TenantID: "u1", ProjectID: proj, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"}},
	})
	require.NoError(t, err)
	err = svc.Push(context.Background(), delivery.Push{
		Installation: heroInstall, Repo: "tggo/iamhero.dev", Ref: "refs/heads/main", DefaultBranch: "main",
		Commits: []delivery.PushCommit{{SHA: "m1", Message: "HERO-1"}},
	})
	require.Error(t, err, "a lookup failure must reach the webhook as 500 so GitHub redelivers")
}

func TestService_PushAndPR(t *testing.T) {
	proj := bson.NewObjectID()
	t99 := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-99", ProjectID: proj}
	t100 := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-100", ProjectID: proj}
	store := memStore{}
	svc, err := New(Config{
		Storage: store, Logger: zap.NewNop(), Installs: installs{heroInstall: {"u1"}},
		Routes: routes{{TenantID: "u1", ProjectID: proj, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"}},
		Tasks:  tasks{"u1/HERO-99": t99, "u1/HERO-100": t100},
	})
	require.NoError(t, err)
	ctx := context.Background()
	get := func(task *taskmodel.Task) *model.Delivery {
		d, findErr := store.Find(tenant.Set(ctx, "u1"), task.ID)
		require.NoError(t, findErr)
		return d
	}

	// A feature branch: every commit is HERO-99 work; one also names HERO-100.
	require.NoError(t, svc.Push(ctx, delivery.Push{
		Installation: heroInstall, Repo: "tggo/iamhero.dev", Ref: "refs/heads/feature/HERO-99-x", DefaultBranch: "main", After: "b2",
		Commits: []delivery.PushCommit{{SHA: "b1", Message: "wip"}, {SHA: "b2", Message: "also HERO-100\n\nbody"}},
	}))
	assert.Equal(t, model.StageBranch, get(t99).Stage())
	assert.Len(t, get(t99).Commits, 2)
	assert.Len(t, get(t100).Commits, 1)
	assert.Empty(t, get(t100).Branches, "the branch is HERO-99's, not HERO-100's")

	require.NoError(t, svc.PullRequest(ctx, &delivery.PullRequest{Installation: heroInstall, Repo: "tggo/iamhero.dev", Number: 5, State: "open", HeadBranch: "feature/HERO-99-x"}))
	assert.Equal(t, model.StagePR, get(t99).Stage())
	require.NoError(t, svc.PullRequest(ctx, &delivery.PullRequest{Installation: heroInstall, Repo: "tggo/iamhero.dev", Number: 5, State: "closed", Merged: true, MergeSHA: "abc123merge", HeadBranch: "feature/HERO-99-x"}))
	assert.Equal(t, model.StageMerged, get(t99).Stage())
	assert.True(t, get(t99).HasCommit("abc123merge"), "a deploy must find the task by the PR merge commit")

	// Direct to main (this repo's way): merged at once.
	require.NoError(t, svc.Push(ctx, delivery.Push{
		Installation: heroInstall, Repo: "tggo/iamhero.dev", Ref: "refs/heads/main", DefaultBranch: "main",
		Commits: []delivery.PushCommit{{SHA: "m1", Message: "feat: y (HERO-100)"}},
	}))
	assert.Equal(t, model.StageMerged, get(t100).Stage())

	// Unknown repo, tags, unknown keys: nothing happens, no error.
	require.NoError(t, svc.Push(ctx, delivery.Push{Installation: heroInstall, Repo: "x/y", Ref: "refs/heads/HERO-99"}))
	require.NoError(t, svc.Push(ctx, delivery.Push{Installation: heroInstall, Repo: "tggo/iamhero.dev", Ref: "refs/tags/v1"}))
	require.NoError(t, svc.Push(ctx, delivery.Push{
		Installation: heroInstall, Repo: "tggo/iamhero.dev", Ref: "refs/heads/main", DefaultBranch: "main",
		Commits: []delivery.PushCommit{{SHA: "m2", Message: "HERO-999"}},
	}))
	assert.Len(t, store, 2)
}

func (m memStore) Undeployed(_ context.Context, _ bson.ObjectID, _ string) ([]model.Delivery, error) {
	return nil, nil
}

func TestService_ByTasks_KeyedByTask(t *testing.T) {
	store := memStore{}
	svc, err := New(Config{Storage: store, Routes: routes{}, Tasks: tasks{}, Installs: installs{}, Logger: zap.NewNop()})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	a, b := bson.NewObjectID(), bson.NewObjectID()
	d := &model.Delivery{TaskID: a}
	d.SetBranch(model.Branch{Name: "f/HERO-1"})
	require.NoError(t, store.Save(ctx, d))

	got, err := svc.ByTasks(ctx, []bson.ObjectID{a, b})
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Contains(t, got, a)
}

// HERO-116: a git_remote rule is not enough; the tenant must own the
// installation that sent the event.
func TestService_Push_OnlyBoundTenants(t *testing.T) {
	mine, theirs := bson.NewObjectID(), bson.NewObjectID()
	tMine := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", ProjectID: mine}
	tTheirs := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", ProjectID: theirs}
	store := memStore{}
	svc, err := New(Config{
		Storage: store, Logger: zap.NewNop(), Installs: installs{heroInstall: {"u1"}},
		Routes: routes{
			{TenantID: "u1", ProjectID: mine, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"},
			{TenantID: "u2", ProjectID: theirs, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"},
		},
		Tasks: tasks{"u1/HERO-1": tMine, "u2/HERO-1": tTheirs},
	})
	require.NoError(t, err)
	push := delivery.Push{
		Installation: heroInstall, Repo: "tggo/iamhero.dev", Ref: "refs/heads/main", DefaultBranch: "main",
		Commits: []delivery.PushCommit{{SHA: "m1", Message: "fix: secret thing (HERO-1)"}},
	}
	require.NoError(t, svc.Push(context.Background(), push))
	_, err = store.Find(tenant.Set(context.Background(), "u1"), tMine.ID)
	require.NoError(t, err, "the bound tenant gets the record")
	_, err = store.Find(tenant.Set(context.Background(), "u2"), tTheirs.ID)
	require.ErrorIs(t, err, delivery.ErrNotFound, "a tenant that only added the git_remote gets nothing")

	push.Installation = 99 // an installation nobody bound
	require.NoError(t, svc.Push(context.Background(), push))
	assert.Len(t, store, 1)
}
