//go:build integration

package storage

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func lines(t *testing.T) *Lines {
	s := NewLines(dockermongo.OwnDatabase(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

func TestLines_OneLinePerProjectAndTenant(t *testing.T) {
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	s, project := lines(t), bson.NewObjectID()
	_, err := s.Get(alice, project)
	require.ErrorIs(t, err, release.ErrNotFound)
	require.NoError(t, s.SaveProblem(alice, project, "x"), "no line is made by a problem")
	require.NoError(t, s.SaveRead(alice, &model.Line{ProjectID: project, Repo: "acme/app", Head: "h"}), "nor by a read")
	_, err = s.Get(alice, project)
	require.ErrorIs(t, err, release.ErrNotFound)

	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, s.SetProduction(alice, project, "acme/app", "0", at))
	require.NoError(t, s.SetProduction(alice, project, "acme/app", "1", at))
	_, err = s.Get(bob, project)
	require.ErrorIs(t, err, release.ErrNotFound)

	require.NoError(t, s.SaveProblem(alice, project, "GitHub is down"))
	require.NoError(t, s.SaveRead(alice, &model.Line{ProjectID: project, Repo: "acme/other", Head: "h"}))
	l, err := s.Get(alice, project)
	require.NoError(t, err)
	assert.Equal(t, []string{"1", "", "GitHub is down"}, []string{l.Production, l.Head, l.Problem}, "a read of another repo is left alone")

	require.NoError(t, s.SaveRead(alice, &model.Line{ProjectID: project, Repo: "acme/app", Head: "h", Base: "1", Total: 1,
		Production: "not stored", Checks: []string{"not stored"}, Commits: []model.Commit{{SHA: "h"}}}))
	l, err = s.Get(alice, project)
	require.NoError(t, err)
	assert.Equal(t, []string{"1", "h", "1", ""}, []string{l.Production, l.Head, l.Base, l.Problem}, "a read ends the problem")
	assert.Empty(t, l.Checks)
	require.Len(t, l.Commits, 1)

	require.NoError(t, s.SetProduction(bob, project, "acme/app", "0", at))
	require.NoError(t, s.SetProduction(alice, bson.NewObjectID(), "acme/lib", "0", at))
	require.NoError(t, s.SetChecks(alice, bson.NewObjectID(), []string{"tests"}, "")) // a line without a repo
	got, err := s.OfRepo(context.Background(), "acme/app")
	require.NoError(t, err)
	require.Len(t, got, 2, "of all tenants")
	assert.Empty(t, got[0].Commits)
	assert.Empty(t, got[1].Commits)
	repos, err := s.Repos(context.Background())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"acme/app", "acme/lib"}, repos)
}

// The time of a new required check is noted only when there is one.
func TestLines_SetChecks(t *testing.T) {
	ctx, s, project := tenant.Set(context.Background(), "alice"), lines(t), bson.NewObjectID()
	set := func(from string, names ...string) *model.Line {
		t.Helper()
		require.NoError(t, s.SetChecks(ctx, project, names, from))
		l, err := s.Get(ctx, project)
		require.NoError(t, err)
		time.Sleep(3 * time.Millisecond) // MongoDB keeps milliseconds
		return l
	}
	assert.Zero(t, set("", "tests").ChecksAddedAt, "the line is new")
	l := set(model.ChecksFromPull, "tests", "e2e")
	assert.NotZero(t, l.ChecksAddedAt)
	added := l.ChecksAddedAt
	l = set("", "e2e")
	assert.Equal(t, added, l.ChecksAddedAt, "none is new")
	assert.Equal(t, []any{[]string{"e2e"}, model.ChecksFromPull}, []any{l.Checks, l.ChecksFrom}, "no source keeps the one set")
	assert.Equal(t, model.ChecksFromMain, set(model.ChecksFromMain, "e2e").ChecksFrom)
}

func TestLines_HeadsAndFinishedChecks(t *testing.T) {
	ctx, none := tenant.Set(context.Background(), "alice"), context.Background()
	s, project := lines(t), bson.NewObjectID()
	found, err := s.AddHead(none, "acme/app", "a")
	require.NoError(t, err)
	assert.False(t, found, "nobody releases the repo")
	require.NoError(t, s.SetProduction(ctx, project, "acme/app", "0", time.Now()))
	for _, head := range []string{"a", "b", "a"} {
		found, err = s.AddHead(none, "acme/app", head)
		require.NoError(t, err)
		assert.True(t, found)
	}
	get := func() *model.Line {
		t.Helper()
		l, gerr := s.Get(ctx, project)
		require.NoError(t, gerr)
		return l
	}
	assert.Equal(t, []string{"a", "b"}, get().Heads, "each once")
	for i := range model.MaxHeads {
		_, err = s.AddHead(none, "acme/app", fmt.Sprint(i))
		require.NoError(t, err)
	}
	assert.Len(t, get().Heads, model.MaxHeads)
	assert.Equal(t, "0", get().Heads[0], "the oldest go")

	finished := func(repo, sha, check string) bool {
		t.Helper()
		ok, ferr := s.CheckFinished(none, repo, sha, check)
		require.NoError(t, ferr)
		return ok
	}
	assert.False(t, finished("acme/app", "1", "tests"), "nobody requires it")
	require.NoError(t, s.SetChecks(ctx, project, []string{"tests"}, ""))
	assert.False(t, finished("acme/app", "elsewhere", "tests"), "not a commit of the branch")
	assert.False(t, finished("acme/lib", "1", "tests"))
	assert.True(t, finished("acme/app", "1", "tests"), "a head whose read is still to come")
	require.NoError(t, s.SaveRead(ctx, &model.Line{ProjectID: project, Repo: "acme/app", Commits: []model.Commit{{SHA: "read"}}}))
	assert.True(t, finished("acme/app", "read", "tests"), "a commit of the line")
	require.NoError(t, s.SetChecks(ctx, project, []string{"tests"}, model.ChecksFromPull))
	assert.True(t, finished("acme/app", "elsewhere", "tests"), "its commit may be merged at this moment")
}

// One note per commit; when there is no room the first goes and its time stays.
func TestLines_CheckNotesAreBounded(t *testing.T) {
	ctx, s, project := tenant.Set(context.Background(), "alice"), lines(t), bson.NewObjectID()
	require.NoError(t, s.SetProduction(ctx, project, "acme/app", "0", time.Now()))
	require.NoError(t, s.SetChecks(ctx, project, []string{"tests"}, model.ChecksFromPull))
	note := func(sha string) *model.Line {
		t.Helper()
		_, err := s.CheckFinished(context.Background(), "acme/app", sha, "tests")
		require.NoError(t, err)
		l, err := s.Get(ctx, project)
		require.NoError(t, err)
		return l
	}
	var l *model.Line
	for i := range model.MaxCheckNotes {
		l = note(fmt.Sprint(i))
	}
	assert.Len(t, note("0").CheckNotes, model.MaxCheckNotes, "one per commit")
	assert.Zero(t, l.NotesLostAt)
	first := note("0").CheckNotes[0]
	l = note("new")
	assert.Len(t, l.CheckNotes, model.MaxCheckNotes)
	assert.Equal(t, "1", first.SHA, "the one noted again went to the end")
	assert.Equal(t, "2", l.CheckNotes[0].SHA)
	assert.Equal(t, first.At, l.NotesLostAt)
}
