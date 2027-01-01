package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/ghinstall"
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

func (m memStore) OpenPRsOf(ctx context.Context, ids []bson.ObjectID) ([]model.Delivery, error) {
	return m.ByTasks(ctx, ids)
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

func (m memStore) WithHead(ctx context.Context, sha string) ([]model.Delivery, error) {
	var out []model.Delivery
	for k, d := range m {
		head := slices.ContainsFunc(d.PRs, func(p model.PR) bool { return p.HeadSHA == sha })
		if strings.HasPrefix(k, tenant.MustGet(ctx)) && (head || d.HasCommit(sha)) {
			out = append(out, *d)
		}
	}
	return out, nil
}

func (m memStore) WithMerge(ctx context.Context, sha string) ([]model.Delivery, error) {
	var out []model.Delivery
	for k, d := range m {
		if strings.HasPrefix(k, tenant.MustGet(ctx)) && slices.ContainsFunc(d.PRs, func(p model.PR) bool { return p.MergeSHA == sha }) {
			out = append(out, *d)
		}
	}
	return out, nil
}

func (m memStore) WithPR(ctx context.Context, projectID bson.ObjectID, number int) ([]model.Delivery, error) {
	return m.ofProject(ctx, projectID, func(p *model.PR) bool { return p.Number == number }), nil
}

func (m memStore) WithHold(ctx context.Context, projectID, holdID bson.ObjectID) ([]model.Delivery, error) {
	return m.ofProject(ctx, projectID, func(p *model.PR) bool {
		return slices.ContainsFunc(p.Holds, func(h model.PRHold) bool { return h.ID == holdID })
	}), nil
}

func (m memStore) ofProject(ctx context.Context, projectID bson.ObjectID, fits func(*model.PR) bool) []model.Delivery {
	var out []model.Delivery
	for k, d := range m {
		if strings.HasPrefix(k, tenant.MustGet(ctx)) && d.ProjectID == projectID && slices.ContainsFunc(d.PRs, func(p model.PR) bool { return fits(&p) }) {
			out = append(out, *d)
		}
	}
	return out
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

// SharesIssues: alice owns every connection, "allowed" in the repo name is her tick.
func (m installs) SharesIssues(_ context.Context, _ int64, repo string, u *ghinstall.Use) (bool, error) {
	if strings.Contains(repo, "broken") {
		return false, errors.New("run defaults cannot be read")
	}
	return u.PersonID == "alice" || strings.Contains(repo, "allowed"), nil
}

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
		Routes: routes{{TenantID: "u1", ProjectID: proj, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/alice/portal"}},
	})
	require.NoError(t, err)
	err = svc.Push(context.Background(), &delivery.Push{
		Installation: heroInstall, Repo: "alice/portal", Ref: "refs/heads/main", DefaultBranch: "main",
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
		Routes: routes{{TenantID: "u1", ProjectID: proj, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/alice/portal"}},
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
	require.NoError(t, svc.Push(ctx, &delivery.Push{
		Installation: heroInstall, Repo: "alice/portal", Ref: "refs/heads/feature/HERO-99-x", DefaultBranch: "main", After: "b2",
		Commits: []delivery.PushCommit{{SHA: "b1", Message: "wip"}, {SHA: "b2", Message: "also HERO-100\n\nbody"}},
	}))
	assert.Equal(t, model.StageBranch, get(t99).Stage())
	assert.Len(t, get(t99).Commits, 2)
	assert.Len(t, get(t100).Commits, 1)
	assert.Empty(t, get(t100).Branches, "the branch is HERO-99's, not HERO-100's")

	require.NoError(t, svc.PullRequest(ctx, &delivery.PullRequest{Installation: heroInstall, Repo: "alice/portal", Number: 5, State: "open", HeadBranch: "hero/HERO-99"}))
	assert.Equal(t, model.StagePR, get(t99).Stage())
	require.NoError(t, svc.PullRequest(ctx, &delivery.PullRequest{Installation: heroInstall, Repo: "alice/portal", Number: 5, State: "closed", Merged: true, MergeSHA: "abc123merge", HeadBranch: "hero/HERO-99", HeadSHA: "headsha"}))
	assert.Equal(t, model.StageMerged, get(t99).Stage())
	assert.Equal(t, "headsha", get(t99).PRs[0].HeadSHA)
	assert.True(t, get(t99).HasCommit("abc123merge"), "a deploy must find the task by the PR merge commit")

	// Direct to main (this repo's way): merged at once.
	require.NoError(t, svc.Push(ctx, &delivery.Push{
		Installation: heroInstall, Repo: "alice/portal", Ref: "refs/heads/main", DefaultBranch: "main",
		Commits: []delivery.PushCommit{{SHA: "m1", Message: "feat: y (HERO-100)"}},
	}))
	assert.Equal(t, model.StageMerged, get(t100).Stage())

	// Unknown repo, tags, unknown keys: nothing happens, no error.
	require.NoError(t, svc.Push(ctx, &delivery.Push{Installation: heroInstall, Repo: "x/y", Ref: "refs/heads/HERO-99"}))
	require.NoError(t, svc.Push(ctx, &delivery.Push{Installation: heroInstall, Repo: "alice/portal", Ref: "refs/tags/v1"}))
	require.NoError(t, svc.Push(ctx, &delivery.Push{
		Installation: heroInstall, Repo: "alice/portal", Ref: "refs/heads/main", DefaultBranch: "main",
		Commits: []delivery.PushCommit{{SHA: "m2", Message: "HERO-999"}},
	}))
	assert.Len(t, store, 2)
}

// DeployedRepos: a commit of the project with a release.
func (m memStore) DeployedRepos(ctx context.Context, projectID bson.ObjectID, repos []string) ([]string, error) {
	out := slices.DeleteFunc(slices.Clone(repos), func(repo string) bool {
		return !slices.ContainsFunc(slices.Collect(maps.Values(m)), func(d *model.Delivery) bool {
			return d.TenantID == tenant.Get(ctx) && d.ProjectID == projectID && slices.ContainsFunc(d.Commits, func(c model.Commit) bool { return c.Repo == repo && !c.ReleasedAt.IsZero() })
		})
	})
	if len(out) == 0 {
		return nil, nil // as the storage answers: nil for none
	}
	return out, nil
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
