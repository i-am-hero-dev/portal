//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestMergeQuestions(t *testing.T) {
	ses, ctx, now := dockermongo.OwnDatabase(t), context.Background(), utc.Now()
	id := bson.NewObjectID()
	_, err := ses.Collection("task_deliveries").InsertOne(ctx, &deliverymodel.Delivery{ID: bson.NewObjectID(), TenantID: "acme", TaskID: id, TaskKey: "DEMO-1", PRs: []deliverymodel.PR{
		{Repo: "acme/app", Number: 12, State: deliverymodel.PRMerged}, {Repo: "acme/app", Number: 14, State: deliverymodel.PROpen, Fork: true},
		{Repo: "acme/app", Number: 15}, {Repo: "acme/web", Number: 15},
	}})
	require.NoError(t, err)
	asks := func(qid, hands string) model.Question { return model.Question{ID: qid, Text: "?", OwnerHands: hands} }
	answered := asks("Q2", "Merge of acme/app PR #12")
	answered.AnsweredAt = &now
	_, err = ses.Collection("tasks").InsertMany(ctx, []any{
		&model.Task{ID: id, TenantID: "acme", Key: "DEMO-1", Questions: []model.Question{
			asks("Q1", "Merge of acme/app PR #12 (changes the rules file)"), answered, asks("Q3", "Merge of acme/app PR #1"),
			asks("Q4", "Merge of acme/app PR #14"), asks("Q5", "A token for acme/app PR #12"), asks("Q6", "Merge of acme/app PR #12"),
			asks("Q7", "Merge PR #12"), {ID: "Q8", Text: "Please merge PR #12 (DEMO-1). It has an ok review.", OwnerHands: "repository access"}, asks("Q9", "merge acme/app#12"),
			// Not plain: two repos, a longer number, another number, another request, a choice, a mention.
			asks("Q10", "Merge PR #15"), asks("Q11", "Merge PR #123"), {ID: "Q12", Text: "Or close #13?", OwnerHands: "Merge PR #12"},
			asks("Q13", "Merge PR #12 after you changed the rules"), asks("Q14", "Merge PR #12 or wait"), asks("Q15", "A yes to merge PR #12"), asks("Q16", "Merged PR #12"),
			asks("Q17", "Merge acme/web PR #12"), {ID: "Q18", Text: "?", OwnerHands: "Merge PR #12? Or wait for approval?"},
			{ID: "Q19", Text: "Merge acme/web#12?", OwnerHands: "Merge acme/app#12"}, asks("Q20", "Merge PR #12? (or wait for approval?)"),
			asks("Q21", "Merge PR #12 (or close it)"), {ID: "Q23", Text: "Or wait for approval?", OwnerHands: "Merge PR #12"},
			{ID: "Q24", Text: "Should we merge b/app#12?", OwnerHands: "Merge acme/app#12"}, {ID: "Q22", Text: "Merge acme/web#12 or wait", OwnerHands: "Merge acme/app#12"},
			// The other field names another repo, or is a decision of its own.
			{ID: "Q25", Text: "Should we merge b/app#12?", OwnerHands: "Merge PR #12"}, {ID: "Q26", Text: "It is built on b/app#12.", OwnerHands: "Merge PR #12"},
			{ID: "Q27", Text: "Should we wait for approval?", OwnerHands: "Merge PR #12"}, {ID: "Q28", Text: "Name a date for the launch.", OwnerHands: "Merge PR #12"},
			{ID: "Q29", Text: "Merge PR #12", OwnerHands: "A token for the shop"}, {ID: "Q30", Text: "Please merge PR #12. It has an ok review. Then name a date.", OwnerHands: "repository access"},
			{ID: "Q31", Text: "Please merge PR #12. It has an ok, or close it.", OwnerHands: ""}, asks("Q32", "Merge PR #12 (b/app#12)"),
			asks("Q34", "Merge PR #12. It has an ok review. Name a date."), asks("Q35", "Merge PR #12 (and name a date)"), asks("Q36", "Merge PR #12. It has an ok review and green checks, name a date."),
			{ID: "Q37", Text: "Is repository access enough?", OwnerHands: "Merge PR #12"}, {ID: "Q43", Text: "Merge PR #12? Or wait for approval?", OwnerHands: "repository access"},
			// Its answer does more than the merge.
			{ID: "Q38", Text: "Merge PR #12?", Commits: []string{"a1b2c3d4"}}, {ID: "Q39", Text: "Merge PR #12?", Publish: &model.Publish{}},
			{ID: "Q40", Text: "Merge PR #12?", Gap: "gap-1"}, {ID: "Q41", Text: "Merge PR #12?", Ref: "ref-1"}, {ID: "Q42", Text: "Merge PR #12?", Recommended: "Yes, and close #13."},
			{ID: "Q33", Text: "Please merge PR #12 (DEMO-1). It has an ok review and green checks, but it changes .acme/rules.yaml, so iamhero leaves the merge to you.", OwnerHands: "Merge of acme/app PR #12 (changes .acme/rules.yaml, which agents may not merge)"},
			{ID: "Q44", Text: "May it be merged?", OwnerHands: "Merge PR #12"},
		}},
		&model.Task{ID: bson.NewObjectID(), TenantID: "acme", Key: "DEMO-2", Questions: []model.Question{asks("Q1", "Merge of acme/app PR #12")}},
	})
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, migrations.MergeQuestions(ses, zap.NewNop()).Up(ctx))
	}
	tied := func(key string) (ids []string) {
		var got model.Task
		require.NoError(t, ses.Collection("tasks").FindOne(ctx, bson.M{"key": key}).Decode(&got))
		for _, q := range got.Questions {
			if q.MergePR != nil {
				assert.Equal(t, model.PullRef{Repo: "acme/app", Number: 12}, *q.MergePR)
				ids = append(ids, q.ID)
			}
		}
		return ids
	}
	// The state of the pull request after the request (Q8, Q33) leaves it one. Whatever else a field
	// says keeps the question open: only the owner can answer it.
	assert.Equal(t, []string{"Q1", "Q6", "Q7", "Q8", "Q9", "Q33", "Q44"}, tied("DEMO-1"))
	assert.Empty(t, tied("DEMO-2"), "no record of its pull requests")
}
