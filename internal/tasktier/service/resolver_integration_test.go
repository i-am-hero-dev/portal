//go:build integration

package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/service"
	"iamhero.dev/internal/tasktier/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// fakeRepo stands in for GitHub: the default branch of one repo.
type fakeRepo struct {
	sha     string
	content string // "" = no file
	err     error
	reads   int // calls that fetched content
}

func (f *fakeRepo) ReadTierFile(_ context.Context, _, _, known string) (tasktier.FileRead, error) {
	if f.err != nil {
		return tasktier.FileRead{}, f.err
	}
	if known != "" && known == f.sha {
		return tasktier.FileRead{HeadSHA: f.sha, Unchanged: true}, nil
	}
	f.reads++
	return tasktier.FileRead{HeadSHA: f.sha, Found: f.content != "", Content: []byte(f.content)}, nil
}

type fixedRepo string

func (r *fixedRepo) ProjectRepo(context.Context, bson.ObjectID) (string, error) {
	return string(*r), nil
}

type env struct {
	svc   *service.Service
	repo  *fakeRepo
	def   *fixedRepo
	now   time.Time
	ctx   context.Context
	pid   bson.ObjectID
	sets  *storage.SetStorage
	reads *storage.ReadStorage
}

func newEnv(t *testing.T) *env {
	t.Helper()
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_tasktier")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	e := &env{repo: &fakeRepo{sha: "a1"}, def: new(fixedRepo), now: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC), pid: bson.NewObjectID()}
	e.ctx = tenant.Set(context.Background(), "u1")
	e.sets, e.reads = storage.NewSetStorage(ses), storage.NewReadStorage(ses)
	require.NoError(t, e.sets.EnsureIndexes(e.ctx))
	require.NoError(t, e.reads.EnsureIndexes(e.ctx))
	e.svc, err = service.New(service.Config{Sets: e.sets, Reads: e.reads, Files: e.repo, Repos: e.def, Logger: zap.NewNop(), NowFunc: func() time.Time { return e.now }})
	require.NoError(t, err)
	return e
}

const goodFile = "tiers:\n  - name: only\n    describe: The repo's one tier.\n    automerge: true\n"

// S6: a new user gets a copy of the built-in set, edits never reach it.
func TestActive_NewUserGetsCopyOfBuiltin(t *testing.T) {
	e := newEnv(t)
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUser, a.Source)
	assert.Equal(t, tasktier.Builtin().Names(), a.Set.Names())
	for _, tier := range a.Set {
		assert.Equal(t, tier.Name == "contract", tier.PersonCheck)
	}

	issues, err := e.svc.SaveUser(e.ctx, goodFile)
	require.NoError(t, err)
	require.Empty(t, issues)
	a, err = e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, []string{"only"}, a.Set.Names())
	assert.Equal(t, tasktier.Builtin().Names(), tasktier.Builtin().Names(), "built-in untouched")

	other := tenant.Set(context.Background(), "u2")
	a, err = e.svc.Active(other, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.Builtin().Names(), a.Set.Names(), "another user still has the copy")
}

func TestActive_ProjectSetReplacesUserSet(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.svc.CopyUserToProject(e.ctx, e.pid))
	issues, err := e.svc.SaveProject(e.ctx, e.pid, goodFile)
	require.NoError(t, err)
	require.Empty(t, issues)
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceProject, a.Source)
	assert.Equal(t, []string{"only"}, a.Set.Names())
	assert.Equal(t, a.Set.Version(), a.Version)

	require.NoError(t, e.svc.ClearProject(e.ctx, e.pid))
	a, err = e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUser, a.Source)
}

// S1 and S2: the default branch file replaces both sets. The fake serves only
// the default branch, as the GitHub adapter does (its own test checks that).
func TestActive_RepoFileReplacesProjectAndUserSets(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	_, err := e.svc.SaveProject(e.ctx, e.pid, "tiers:\n  - name: proj\n")
	require.NoError(t, err)
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceRepo, a.Source)
	assert.Equal(t, "repo acme/app@a1", a.Label())
	assert.Equal(t, []string{"only"}, a.Set.Names())
	assert.NotEmpty(t, a.Version)
	assert.False(t, a.Stale)
	require.Len(t, a.Levels, 3)
	assert.True(t, a.Levels[0].Present && a.Levels[1].Present && a.Levels[2].Present)
}

// S7: a first file that is invalid means unavailable, never the user's set.
// S3: the issues say the line.
func TestActive_FirstFileInvalidIsUnavailable(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", "tiers:\n  - name: a\n  - name: a\n"
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUnavailable, a.Source)
	assert.Empty(t, a.Set)
	require.Len(t, a.Issues, 1)
	assert.Contains(t, a.Issues[0].String(), "line 3: name: duplicate tier name")
}

func TestActive_InvalidAfterValidKeepsLastValidAsStale(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	_, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)

	e.now, e.repo.sha, e.repo.content = e.now.Add(11*time.Minute), "b2", "tiers:\n  - name: a\n    nope: 1\n"
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceRepo, a.Source)
	assert.True(t, a.Stale)
	assert.Equal(t, []string{"only"}, a.Set.Names())
	assert.Equal(t, "a1", a.SHA, "the sha of the valid read")
	require.NotEmpty(t, a.Issues)
}

func TestActive_ReadErrorKeepsLastValidAndNoValidMeansUnavailable(t *testing.T) {
	e := newEnv(t)
	*e.def = "acme/app"
	e.repo.err = errors.New("github down")
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUnavailable, a.Source, "never read, cannot read: unavailable")
	assert.Contains(t, a.Problem, "github down")

	e.repo.err, e.repo.content = nil, goodFile
	e.now = e.now.Add(11 * time.Minute)
	a, err = e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceRepo, a.Source)
	assert.False(t, a.Stale)

	e.repo.err = errors.New("github down")
	e.now = e.now.Add(11 * time.Minute)
	a, err = e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceRepo, a.Source)
	assert.True(t, a.Stale)
	assert.Equal(t, []string{"only"}, a.Set.Names())
	assert.Contains(t, a.Problem, "github down")
}

func TestActive_MissingAndDeletedFileFallBack(t *testing.T) {
	e := newEnv(t)
	*e.def = "acme/app"
	a, err := e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUser, a.Source, "no file: the user's set")

	e.repo.content = goodFile
	e.now = e.now.Add(11 * time.Minute)
	a, _ = e.svc.Active(e.ctx, e.pid)
	assert.Equal(t, tasktier.SourceRepo, a.Source)

	e.repo.content, e.repo.sha = "", "c3"
	e.now = e.now.Add(11 * time.Minute)
	a, err = e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUser, a.Source, "file deleted: back to the lower level")

	// a GitHub error after a known-missing file must not make it unavailable
	e.repo.err = errors.New("github down")
	e.now = e.now.Add(11 * time.Minute)
	a, err = e.svc.Active(e.ctx, e.pid)
	require.NoError(t, err)
	assert.Equal(t, tasktier.SourceUser, a.Source)
}
