//go:build integration

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/filltest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func steps(t *testing.T) *Steps {
	s := NewSteps(dockermongo.OwnDatabase(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

// Only a later run of a step replaces the stored one.
func TestSteps_OnlyALaterRunReplaces(t *testing.T) {
	ctx, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	s, project, now := steps(t), bson.NewObjectID(), utc.Now().Truncate(time.Millisecond)
	save := func(name, sha, conclusion string, at time.Time) {
		t.Helper()
		require.NoError(t, s.Save(ctx, &model.Step{ProjectID: project, SHA: sha, Name: name, Conclusion: conclusion, At: at, SeenAt: at}))
	}
	of := func(ctx context.Context, sha string) []model.Step {
		t.Helper()
		got, err := s.Of(ctx, project, sha)
		require.NoError(t, err)
		return got
	}
	save("tests", "a", "first", now)
	save("tests", "a", "same time", now)
	save("tests", "a", "older", now.Add(-time.Second))
	require.Len(t, of(ctx, "a"), 1)
	assert.Equal(t, "first", of(ctx, "a")[0].Conclusion)
	save("tests", "a", "later", now.Add(time.Millisecond))
	assert.Equal(t, "later", of(ctx, "a")[0].Conclusion)

	save("build", "a", "x", now.Add(-time.Hour))
	save("tests", "b", "newest", now.Add(time.Second))
	got := of(ctx, "a")
	require.Len(t, got, 2)
	assert.Equal(t, []string{"build", "tests"}, []string{got[0].Name, got[1].Name}, "the oldest first")
	assert.Empty(t, of(bob, "a"))
	last, err := s.Last(ctx, project, "tests")
	require.NoError(t, err)
	assert.Equal(t, "b", last.SHA)
	none, err := s.Last(ctx, project, "deploy")
	require.NoError(t, err)
	assert.Nil(t, none)
	since, err := s.Since(ctx, project, "tests", now.Add(time.Millisecond))
	require.NoError(t, err)
	require.Len(t, since, 1, "after, not at")
	assert.Equal(t, "b", since[0].SHA)
}

// What failed is stored for the run that is being read, once; the failure is not told twice.
func TestSteps_LogRead(t *testing.T) {
	ctx, s, project := tenant.Set(context.Background(), "alice"), steps(t), bson.NewObjectID()
	now := utc.Now().Truncate(time.Millisecond)
	stored := &model.Step{ProjectID: project, SHA: "a", Name: "tests", At: now, SeenAt: now.Add(model.LogWait), Log: model.LogReading}
	require.NoError(t, s.Save(ctx, stored))
	get := func() model.Step {
		t.Helper()
		got, err := s.Of(ctx, project, "a")
		require.NoError(t, err)
		require.Len(t, got, 1)
		return got[0]
	}
	read := func(at time.Time, more int, when time.Time) model.Step {
		t.Helper()
		require.NoError(t, s.LogRead(ctx, &model.Step{ProjectID: project, SHA: "a", Name: "tests", At: at, Log: model.LogRead, More: more}, when))
		return get()
	}
	assert.Equal(t, model.LogReading, read(now.Add(time.Second), 1, now).Log, "another run")
	got := read(now, 2, now)
	assert.Equal(t, []any{model.LogRead, 2, now}, []any{got.Log, got.More, got.SeenAt}, "told now")
	assert.Equal(t, 2, read(now, 3, now.Add(-time.Hour)).More, "read already")

	stored.At, stored.SeenAt = now.Add(time.Minute), now
	require.NoError(t, s.Save(ctx, stored))
	assert.Equal(t, now, read(stored.At, 1, now.Add(time.Hour)).SeenAt, "one that was told is not told later")

	err := s.LogRead(context.Background(), stored, now)
	require.ErrorContains(t, err, "no tenant")
	assert.Equal(t, 401, errx.HTTPStatus(err))
}

// Every field of a step is written and read back, also those of a later run that says
// less: a field that the write leaves out keeps what the earlier run said.
func TestSteps_EveryFieldIsStored(t *testing.T) {
	ctx, s := tenant.Set(context.Background(), "alice"), steps(t)
	full := &model.Step{}
	filltest.Fill(full)
	full.SeenAt = utc.Now().Truncate(time.Millisecond) // an old step is removed by the database
	stored := func() model.Step {
		t.Helper()
		got, err := s.Of(ctx, full.ProjectID, full.SHA)
		require.NoError(t, err)
		require.Len(t, got, 1)
		return got[0]
	}
	require.NoError(t, s.Save(ctx, full))
	want := *full
	want.ID, want.TenantID = stored().ID, "alice"
	assert.Equal(t, want, stored())

	later := model.Step{ProjectID: full.ProjectID, SHA: full.SHA, Name: full.Name, At: full.At.Add(time.Second), SeenAt: full.SeenAt}
	require.NoError(t, s.Save(ctx, &later))
	later.ID, later.TenantID = want.ID, "alice"
	assert.Equal(t, later, stored())

	// What failed in a job is written by its read.
	read := later
	read.At, read.Log = later.At.Add(time.Second), model.LogReading
	require.NoError(t, s.Save(ctx, &read))
	filltest.Fill(&read.Failures)
	read.Log, read.More = model.LogRead, 3
	require.NoError(t, s.LogRead(ctx, &read, read.SeenAt.Add(time.Hour)))
	assert.Equal(t, read, stored())
}
