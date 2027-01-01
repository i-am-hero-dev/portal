//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Both reads of verdicts, for the merge gate and for the task, date a late comment by its decision.
func TestComments_AVerdictStandsAtItsDecision(t *testing.T) {
	s := storage.NewCommentMongoStorage(dockermongo.PackageDatabase(t), zap.NewNop())
	ctx, task := tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	decided := utc.Now().Add(-time.Hour).Truncate(time.Millisecond)
	add := func(v *model.Review) *model.Comment {
		c := &model.Comment{TenantID: "alice", TaskID: task, Type: model.CommentReview, Body: "read", Review: v}
		require.NoError(t, s.Create(ctx, c))
		return c
	}
	first := add(&model.Review{Verdict: model.ReviewBack})
	late := add(&model.Review{Verdict: model.ReviewOK, DecidedAt: decided})

	for name, read := range map[string]func() ([]*model.Comment, error){
		"all":      func() ([]*model.Comment, error) { return s.FindByTaskID(ctx, task) },
		"verdicts": func() ([]*model.Comment, error) { return s.Verdicts(ctx, []bson.ObjectID{task}) },
	} {
		got, err := read()
		require.NoError(t, err, name)
		require.Len(t, got, 2, name)
		assert.Equal(t, []bson.ObjectID{late.ID, first.ID}, []bson.ObjectID{got[0].ID, got[1].ID}, name)
		assert.True(t, decided.Equal(got[0].CreatedAt), name)
	}
}
