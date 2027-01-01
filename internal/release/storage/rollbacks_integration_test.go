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
	"iamhero.dev/pkg/tenant"
)

func TestRollbacks_AnIDIsOfItsFirstMark(t *testing.T) {
	ctx, other := tenant.Set(context.Background(), "acme"), tenant.Set(context.Background(), "other")
	s, project := NewMarks(dockermongo.OwnDatabase(t)), bson.NewObjectID()
	require.NoError(t, s.EnsureIndexes(ctx))
	since := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	cleared := since.Add(time.Hour)
	add := func(ctx context.Context, project bson.ObjectID, id, sha string, minute int, over *time.Time) {
		require.NoError(t, s.Add(ctx, &model.Mark{ProjectID: project, Kind: model.KindHold, SHA: sha, RollbackID: id,
			At: since.Add(time.Duration(minute) * time.Minute), ClearedAt: over}))
	}
	add(ctx, project, "old", "a", -1, nil)
	add(ctx, project, "old", "b", 1, nil) // told again, for another commit
	add(ctx, project, "twice", "b", 9, nil)
	add(ctx, project, "twice", "a", 5, nil)
	add(ctx, project, "edge", "a", 0, nil)
	add(ctx, project, "over", "a", 7, &cleared)
	add(ctx, project, "", "a", 3, nil) // a hold that no rollback set
	add(ctx, bson.NewObjectID(), "theirs", "a", 3, nil)
	add(other, project, "twice", "a", 2, nil)

	got, err := s.Rollbacks(ctx, project, since)
	require.NoError(t, err)
	var minutes []float64
	for _, at := range got {
		minutes = append(minutes, at.Sub(since).Minutes())
	}
	assert.ElementsMatch(t, []float64{0, 5, 7}, minutes)

	assert.NotPanics(t, func() { // an activity calls it
		got, err = s.Rollbacks(context.Background(), project, since)
	})
	require.Error(t, err)
	assert.Equal(t, 401, errx.HTTPStatus(err))
	assert.Nil(t, got, "without a tenant it reads nobody's")
}
