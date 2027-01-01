//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The sweep gets the asked run of a pending review back. A drop takes the review off its
// list, and never the task key that was recorded meanwhile.
func TestUnfiledAskedReview(t *testing.T) {
	t.Parallel()
	store := storage.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_review_unfiled_asked"), zap.NewNop())
	alice := tenant.Set(context.Background(), "alice")
	run := &model.ReviewRun{Record: bson.NewObjectID(), Run: bson.NewObjectID(), Late: true, RecordTakes: true}
	points := []model.ReviewPoint{{Severity: model.SeverityShould, What: "a rare order"}}
	c := &model.Comment{TenantID: "alice", TaskID: bson.NewObjectID(), Type: model.CommentReview,
		Review: &model.Review{Verdict: model.ReviewOK, FollowUps: points, Unfiled: points, UnfiledOf: run}}
	require.NoError(t, store.Create(alice, c))

	waiting, err := store.Unfiled(context.Background())
	require.NoError(t, err)
	require.Len(t, waiting, 1)
	assert.Equal(t, run, waiting[0].Review.UnfiledOf)
	assert.Equal(t, points, waiting[0].Review.FollowUps, "the sweep writes the text from the whole review")

	require.NoError(t, store.SetReviewFiled(alice, c.ID, "DEMO-2", ""))
	require.NoError(t, store.SetReviewFollowUpTask(alice, c.ID, ""), "a sweep with an old list")
	got, err := store.FindByTaskID(alice, c.TaskID)
	require.NoError(t, err)
	assert.Equal(t, "DEMO-2", got[0].Review.FollowUpTask)
	assert.Nil(t, got[0].Review.UnfiledOf)
	assert.Empty(t, got[0].Review.Unfiled)
}
