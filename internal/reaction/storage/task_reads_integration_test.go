//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// These are the reads of the task storage that the reviews are built on.
func TestTaskReads_HandOvers(t *testing.T) {
	said := taskstore.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_hand_overs"), zap.NewNop())
	ctx, task := tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	named := []taskmodel.CommitRef{{SHA: first}}
	report := &taskmodel.Comment{
		TenantID: "alice", TaskID: task, Type: taskmodel.CommentReport, AuthorID: "tok#one", AuthorName: "MCP · Codex · key 1", AuthorType: string(actor.TypeAgent),
		Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Summary: "built", Commits: named},
	}
	require.NoError(t, said.Create(ctx, report))
	require.NoError(t, said.Create(ctx, &taskmodel.Comment{TenantID: "alice", TaskID: task, Type: taskmodel.CommentReport, AuthorID: "tok#two", Report: &taskmodel.Report{Summary: "goes on"}}))
	all, err := said.HandOvers(ctx, task)
	require.NoError(t, err)
	require.Len(t, all, 1, "progress hands nothing over")
	assert.Equal(t, named, all[0].Report.Commits, "the reviews of them are looked for")
	assert.Equal(t, report.AuthorID, all[0].AuthorID)
	assert.Equal(t, report.AuthorName, all[0].AuthorName)
	assert.Equal(t, report.AuthorType, all[0].AuthorType)
	assert.WithinDuration(t, report.CreatedAt, all[0].CreatedAt, time.Millisecond)
}

func TestTaskReads_ASetAsideVerdictDecidesNothing(t *testing.T) {
	said := taskstore.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_set_aside"), zap.NewNop())
	ctx, task := tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	back := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "wrong commit", SHA: first}
	back.SetAside()
	require.NoError(t, said.Create(ctx, &taskmodel.Comment{TenantID: "alice", TaskID: task, Type: taskmodel.CommentReview, AuthorID: "tok#s1", Review: back}))
	counted, err := said.Verdicts(ctx, []bson.ObjectID{task})
	require.NoError(t, err)
	assert.Empty(t, counted, "nothing that decides reads it")
}

// The sweep finds what is still to file for all tenants, whole and under the task that has
// the review now, until the key of the follow-up task is recorded.
func TestTaskReads_FollowUpsStillToFile(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_unfiled")
	said := taskstore.NewCommentMongoStorage(ses, zap.NewNop())
	alice, bob := tenant.Set(t.Context(), "alice"), tenant.Set(t.Context(), "bob")
	require.NoError(t, said.EnsureIndexes(alice))
	points := []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelySometimes, Where: "shop/price.go:1", What: "a rare order", Fix: "sort it"}}
	hers := &taskmodel.Comment{TenantID: "alice", TaskID: bson.NewObjectID(), Type: taskmodel.CommentReview, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, FollowUps: points, Unfiled: points}}
	his := &taskmodel.Comment{TenantID: "bob", TaskID: bson.NewObjectID(), Type: taskmodel.CommentReview, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, FollowUps: points, Unfiled: points}}
	require.NoError(t, said.Create(alice, hers))
	require.NoError(t, said.Create(bob, his))
	// MongoDB keeps milliseconds: two quick inserts would have no order of their own.
	_, err := ses.Collection("task_comments").UpdateByID(t.Context(), his.ID,
		bson.M{"$set": bson.M{"createdAt": hers.CreatedAt.Add(time.Second)}})
	require.NoError(t, err)
	require.NoError(t, said.Create(alice, &taskmodel.Comment{TenantID: "alice", TaskID: hers.TaskID, Type: taskmodel.CommentReview, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK}}))
	into := bson.NewObjectID()
	_, err = said.MoveToTask(alice, hers.TaskID, into, "DEMO-1")
	require.NoError(t, err)

	left, err := said.Unfiled(t.Context())
	require.NoError(t, err)
	require.Len(t, left, 2, "the oldest first")
	assert.Equal(t, []string{"alice", "bob"}, []string{left[0].TenantID, left[1].TenantID})
	assert.Equal(t, into, left[0].TaskID)
	assert.Equal(t, points, left[0].Review.Unfiled)

	require.NoError(t, said.SetReviewFollowUpTask(alice, hers.ID, "DEMO-2"))
	left, err = said.Unfiled(t.Context())
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, his.ID, left[0].ID)
	assert.Equal(t, points, left[0].Review.Unfiled)
	got, err := said.FindByID(alice, hers.ID)
	require.NoError(t, err)
	assert.Equal(t, "DEMO-2", got.Review.FollowUpTask)
	assert.Empty(t, got.Review.Unfiled)
	filed := points[0]
	filed.Destination = "DEMO-2"
	assert.Equal(t, []taskmodel.ReviewPoint{filed}, got.Review.FollowUps)
}
