//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/filltest"
	"iamhero.dev/pkg/tenant"
)

// Update writes a list of fields. What it leaves alone is named here, so a new field
// of a task is written by Update or is added to this list.
func TestUpdate_RoundTripOfEveryWrittenField(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t), zap.NewNop())
	ctx := tenant.Set(context.Background(), "alice")
	made := &model.Task{TenantID: "alice", ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "before", Status: model.StatusTodo}
	require.NoError(t, store.Create(ctx, made))
	before, err := store.FindByID(ctx, made.ID)
	require.NoError(t, err)

	in := &model.Task{}
	filltest.Fill(in)
	in.TenantID, in.DeletedAt = "alice", nil
	in.ID = made.ID
	in.Rev, in.PendingRev = before.Rev, nil // a save holds only at the revision that its copy was read at
	want := *in
	tokens := search.IndexTokens(in) // of what the caller holds, tags included
	require.NoError(t, store.Update(ctx, in))
	after, err := store.FindByID(ctx, made.ID)
	require.NoError(t, err)

	// Never change.
	want.ProjectID, want.Key, want.Number = before.ProjectID, before.Key, before.Number
	want.CreatedBy, want.CreatedAt, want.DeletedAt = before.CreatedBy, before.CreatedAt, before.DeletedAt
	want.SecretTaint, want.SecFinding, want.Finding, want.FindingRound = before.SecretTaint, before.SecFinding, before.Finding, before.FindingRound
	// Written by their own methods.
	want.StaleAt, want.DaysSinceLastChange = before.StaleAt, before.DaysSinceLastChange
	want.TagHistory, want.Tags, want.References, want.LinkHistory = before.TagHistory, before.Tags, before.References, before.LinkHistory
	want.RunScope, want.RunApproval = before.RunScope, before.RunApproval
	want.Scenarios, want.ScenarioSeq, want.ScenarioRev, want.ScenarioHistory = before.Scenarios, before.ScenarioSeq, before.ScenarioRev, before.ScenarioHistory
	want.Questions, want.QuestionSeq = before.Questions, before.QuestionSeq
	want.LastAnswers, want.AnswersRev, want.AnswersReport, want.LastAnswersBy = before.LastAnswers, before.AnswersRev, before.AnswersReport, before.LastAnswersBy
	want.Verdicts, want.VerdictHistory = before.Verdicts, before.VerdictHistory
	want.QAMarks, want.QAConfirmed = before.QAMarks, before.QAConfirmed // only guarded writes add them
	want.ProdChecks, want.CIChecks, want.ChecksRev = before.ProdChecks, before.CIChecks, before.ChecksRev
	want.Tier, want.PRDReview = before.Tier, before.PRDReview
	want.LastAssignmentEnd = before.LastAssignmentEnd
	want.Claim, want.Repair, want.ClaimLog, want.ClaimStarts = before.Claim, before.Repair, before.ClaimLog, before.ClaimStarts
	want.WaitReleases, want.Assignment, want.ReviewHold, want.Refusals = before.WaitReleases, before.Assignment, before.ReviewHold, before.Refusals
	want.StartedReviews, want.ReviewStarts, want.VerdictCommit = before.StartedReviews, before.ReviewStarts, before.VerdictCommit
	want.Reading, want.FirstHandOut = before.Reading, before.FirstHandOut
	want.WorkRefusals = before.WorkRefusals
	// Set by the storage.
	want.Rev, want.UpdatedAt, want.SearchTokens = before.Rev+1, after.UpdatedAt, tokens
	assert.Equal(t, &want, after)
}

// What a task waits for is read as a list of fields: each of them is there.
func TestFindWaitFields_RoundTripOfEveryReadField(t *testing.T) {
	t.Parallel()
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(context.Background(), "alice")
	want := &model.Task{}
	filltest.Fill(want)
	want.TenantID, want.DeletedAt = "alice", nil
	_, err := ses.Collection("tasks").InsertOne(ctx, want)
	require.NoError(t, err)
	got, err := storage.NewMongoStorage(ses, zap.NewNop()).FindWaitFields(ctx, []bson.ObjectID{want.ID}, nil)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, want.ID, got[0].ID)
	for _, field := range []string{
		"status", "heldFrom", "dependsOn", "heldBy", "heldPassed", "statusHistory.to", "statusHistory.changedAt", "statusHistory.conflictBack",
		"questions.id", "questions.answeredAt", "questions.answeredWith", "questions.ref", "questions.triage", "questions.positions.commentID", "questions.mergePR", "questions.askedAt",
		"scenarios.id", "scenarios.tag", "scenarios.text", "scenarios.updatedAt",
		"prodChecks.scenarioID", "prodChecks.url", "prodChecks.at", "prodChecks.pass",
		"verdicts.id", "verdicts.verdict",
	} {
		assert.Equal(t, filltest.Field(t, want, field), filltest.Field(t, got[0], field), field)
	}
}

// The verdicts behind the lists, and the states a runner asks for, the same way.
func TestFindReviewVerdictsAndTaskStates_RoundTripOfEveryReadField(t *testing.T) {
	t.Parallel()
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(context.Background(), "alice")
	want := &model.Comment{}
	filltest.Fill(want)
	want.TenantID, want.DeletedAt, want.Type = "alice", nil, model.CommentReview
	// An imported verdict is not read, and the time of a verdict is when it was decided.
	want.MergedFrom, want.Review.DecidedAt = "", want.CreatedAt
	_, err := ses.Collection("task_comments").InsertOne(ctx, want)
	require.NoError(t, err)
	got, err := storage.NewCommentMongoStorage(ses, zap.NewNop()).FindReviewVerdicts(ctx, []bson.ObjectID{want.TaskID})
	require.NoError(t, err)
	require.Len(t, got, 1)
	for _, field := range []string{
		"taskID", "authorID", "authorType", "review.verdict", "review.sha", "review.reviewerUnknown", "review.late", "review.takesBack",
		"review.noSecondOpinion", "review.waitsFor", "report.commits.sha", "report.state", "createdAt", "review.decidedAt",
	} {
		assert.Equal(t, filltest.Field(t, want, field), filltest.Field(t, got[0], field), field)
	}

	row := &model.Task{TenantID: "alice", ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "open", Status: model.StatusReview}
	store := storage.NewMongoStorage(ses, zap.NewNop())
	require.NoError(t, store.Create(ctx, row))
	states, err := store.FindTaskStates(ctx, []string{"DEMO-1"}, nil)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, []any{row.ID, "DEMO-1", model.StatusReview}, []any{states[0].ID, states[0].Key, states[0].Status})
}
