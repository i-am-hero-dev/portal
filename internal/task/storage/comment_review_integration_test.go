//go:build integration

package storage_test

import (
	"context"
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

// The commit of a verdict is written once, by its tenant.
func TestSetReviewSHA(t *testing.T) {
	t.Parallel()
	store := storage.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_review_sha"), zap.NewNop())
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	c := &model.Comment{TenantID: "alice", TaskID: bson.NewObjectID(), Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewOK}}
	require.NoError(t, store.Create(alice, c))

	require.Error(t, store.SetReviewSHA(alice, c.ID, ""))
	require.Error(t, store.SetReviewSHA(bob, c.ID, "bbbbbbb"))
	require.NoError(t, store.SetReviewSHA(alice, c.ID, "aaaaaaa"))
	require.Error(t, store.SetReviewSHA(alice, c.ID, "ccccccc"))
	got, err := store.Verdicts(alice, []bson.ObjectID{c.TaskID})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "aaaaaaa", got[0].Review.SHA)
	require.Error(t, store.SetReviewLate(alice, c.ID), "it counts for its commit")

	late := &model.Comment{TenantID: "alice", TaskID: bson.NewObjectID(), Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewBack}}
	require.NoError(t, store.Create(alice, late))
	require.Error(t, store.SetReviewLate(bob, late.ID))
	require.NoError(t, store.SetReviewLate(alice, late.ID))
	got, err = store.Verdicts(alice, []bson.ObjectID{late.TaskID})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.True(t, got[0].Review.Late, "the merge gate reads it")

	own := &model.Comment{TenantID: "alice", TaskID: bson.NewObjectID(), Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewBack}}
	require.NoError(t, store.Create(alice, own))
	require.Error(t, store.SetReviewTakesBack(alice, own.ID, ""))
	require.Error(t, store.SetReviewTakesBack(bob, own.ID, "aaaaaaa"))
	require.NoError(t, store.SetReviewTakesBack(alice, own.ID, "aaaaaaa"))
	got, err = store.Verdicts(alice, []bson.ObjectID{own.TaskID})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "aaaaaaa", got[0].Review.TakesBack, "the merge gate reads it")
	got, err = store.FindReviewVerdicts(alice, []bson.ObjectID{own.TaskID})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "aaaaaaa", got[0].Review.TakesBack, "the lists read it")
}

// Whether an ok is a second opinion can change when more is known of its author.
func TestSetNoSecondOpinion(t *testing.T) {
	t.Parallel()
	store := storage.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_second_opinion"), zap.NewNop())
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	ok := &model.Comment{TenantID: "alice", TaskID: bson.NewObjectID(), Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewOK, SHA: "aaaaaaa"}}
	back := &model.Comment{TenantID: "alice", TaskID: bson.NewObjectID(), Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewBack, SHA: "aaaaaaa"}}
	require.NoError(t, store.Create(alice, ok))
	require.NoError(t, store.Create(alice, back))
	require.Error(t, store.SetNoSecondOpinion(bob, ok.ID, true))
	require.Error(t, store.SetNoSecondOpinion(alice, back.ID, true))
	for _, missing := range []bool{true, false} {
		require.NoError(t, store.SetNoSecondOpinion(alice, ok.ID, missing))
		for _, read := range []func(context.Context, []bson.ObjectID) ([]*model.Comment, error){store.Verdicts, store.FindReviewVerdicts} {
			got, err := read(alice, []bson.ObjectID{ok.TaskID})
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, missing, got[0].Review.NoSecondOpinion)
		}
	}
}

// The task of the follow-ups of a check is recorded on its stored review, by its tenant.
func TestSetReviewFollowUpTask(t *testing.T) {
	t.Parallel()
	store := storage.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_review_follow_up"), zap.NewNop())
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	c := &model.Comment{TenantID: "alice", TaskID: bson.NewObjectID(), Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewOK, FollowUps: []model.ReviewPoint{{Severity: "nit"}, {Severity: "should", CoveredBy: "DEMO-3", Destination: "DEMO-3"}, {Severity: "should"}, {Severity: "should", What: "$x"}}}}
	require.NoError(t, store.Create(alice, c))
	require.Error(t, store.SetReviewFollowUpTask(bob, c.ID, "DEMO-2"))
	require.NoError(t, store.SetReviewFollowUpTask(model.WithFiledWork(alice, []model.ReviewPoint{{What: "$x", Destination: "DEMO-4"}}), c.ID, "DEMO-2"))
	got, err := store.FindByTaskID(alice, c.TaskID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "DEMO-2", got[0].Review.FollowUpTask)
	ps := got[0].Review.FollowUps
	require.Len(t, ps, 4)
	assert.Equal(t, "DEMO-4", ps[3].Destination)
	assert.Empty(t, ps[0].Destination)
	assert.Equal(t, "DEMO-3", ps[1].Destination)
	assert.Equal(t, "DEMO-2", ps[2].Destination)

	require.NoError(t, store.SetReviewFiled(alice, c.ID, "DEMO-2", "Follow-ups in DEMO-2"))
	got, err = store.FindByTaskID(alice, c.TaskID)
	require.NoError(t, err)
	assert.Equal(t, "Follow-ups in DEMO-2", got[0].Body, "the text names the task")
}

// The lists read verdicts in the order they were decided, without those of a merged task.
func TestFindReviewVerdicts_ByDecision(t *testing.T) {
	t.Parallel()
	store := storage.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_review_decided"), zap.NewNop())
	ctx := tenant.Set(context.Background(), "alice")
	task, now := bson.NewObjectID(), utc.Now().Truncate(time.Millisecond)
	add := func(verdict string, at, decided time.Time, from string) {
		require.NoError(t, store.Create(ctx, &model.Comment{TenantID: "alice", TaskID: task, Type: model.CommentReview, CreatedAt: at,
			MergedFrom: from, Review: &model.Review{Verdict: verdict, DecidedAt: decided}}))
	}
	add(model.ReviewOK, now.Add(-2*time.Minute), time.Time{}, "")
	add(model.ReviewBack, now.Add(-time.Minute), now.Add(-3*time.Minute), "")
	add(model.ReviewBack, now, time.Time{}, "DEMO-9")

	got, err := store.FindReviewVerdicts(ctx, []bson.ObjectID{task})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, model.ReviewBack, got[0].Review.Verdict)
	assert.Equal(t, model.ReviewOK, got[1].Review.Verdict)
}
