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
	"iamhero.dev/pkg/tenant"
)

// Two notes of a commit are written in the other order than their times: the
// older one must not make checks count that were read in between.
func TestNoteCheck_ALateWriteDoesNotTurnTheTimeBack(t *testing.T) {
	ctx, project := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	s := NewLines(dockermongo.OwnDatabase(t))
	at := func(second int) time.Time { return time.Date(2026, 1, 1, 0, 0, second, 0, time.UTC) }
	require.NoError(t, s.SetProduction(ctx, project, "acme/app", "0", at(0)))
	read := &model.Commit{SHA: "a", ChecksAt: at(20)}
	for _, step := range []struct {
		second, want int
	}{{10, 10}, {30, 30}, {10, 30}, {40, 40}} {
		_, err := s.coll.UpdateMany(ctx, bson.D{{Key: fieldRepo, Value: "acme/app"}}, noteCheck("a", at(step.second)))
		require.NoError(t, err)
		l, err := s.Get(ctx, project)
		require.NoError(t, err)
		require.Len(t, l.CheckNotes, 1)
		assert.True(t, at(step.want).Equal(l.CheckNotes[0].At), "after %d: %s", step.second, l.CheckNotes[0].At)
		assert.Equal(t, step.want >= 20, l.CheckedSince(read))
	}
}
