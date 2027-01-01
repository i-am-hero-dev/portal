//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

// The time of a mark is the later one of the caller's and the database's.
func TestMarkNoVerdict(t *testing.T) {
	runs, ctx := storage.NewRunStorage(dockermongo.OwnDatabase(t)), t.Context()
	now := utc.Now().Truncate(time.Millisecond)
	for name, c := range map[string]struct{ at, from, to time.Time }{
		"it waited to be written":             {now.Add(-time.Hour), now.Add(-time.Minute), now.Add(time.Minute)},
		"the clock of the database is behind": {now.Add(time.Hour), now.Add(time.Hour), now.Add(time.Hour)},
		"no event":                            {},
	} {
		sha := "a1b2c3d4"
		r := &model.Run{TenantID: "alice", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", Mode: model.ModeAuto, State: model.RunFailed, CommitReview: &model.CommitReview{SHA: sha}, CreatedAt: now, UpdatedAt: now}
		require.NoError(t, runs.Create(ctx, r), name)
		first, err := runs.MarkNoVerdict(ctx, "alice", r.ID, c.at)
		require.NoError(t, err, name)
		require.True(t, first, name)
		got, err := runs.Get(ctx, "alice", r.ID)
		require.NoError(t, err, name)
		assert.True(t, got.CommitReview.NoVerdict, name)
		assert.Equal(t, sha, got.CommitReview.SHA, "%s: the rest stays", name)
		if c.at.IsZero() {
			assert.Nil(t, got.CommitReview.NoVerdictAt, name)
		} else {
			require.NotNil(t, got.CommitReview.NoVerdictAt, name)
			assert.WithinRange(t, *got.CommitReview.NoVerdictAt, c.from, c.to, name)
		}

		again, err := runs.MarkNoVerdict(ctx, "alice", r.ID, now.Add(2*time.Hour))
		require.NoError(t, err, name)
		assert.False(t, again, name)
		after, err := runs.Get(ctx, "alice", r.ID)
		require.NoError(t, err, name)
		assert.Equal(t, got.CommitReview, after.CommitReview, "%s: the first mark stays", name)
	}
}
