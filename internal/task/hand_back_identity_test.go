package task_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// handBack asks the gate about a ready report of an agent that names shas.
func handBack(t *testing.T, said []*model.Comment, head openAt, shas ...string) error {
	t.Helper()
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	comments := taskmocks.NewCommentService(t)
	comments.EXPECT().ListByTask(mock.Anything, tk.ID.Hex()).Return(said, nil).Once()
	gate := &task.BackGate{Comments: comments, History: func(context.Context, string) ([]*model.DescriptionChange, error) { return nil, nil }}
	if head != "" {
		gate.Heads = head
	}
	next := &model.Report{State: model.ReportReadyForReview}
	for _, s := range shas {
		next.Commits = append(next.Commits, model.CommitRef{SHA: s})
	}
	ctx := actor.Set(t.Context(), actor.Actor{ID: "bot", Type: actor.TypeAgent})
	return gate.CheckHandBack(tenant.Set(ctx, "u1"), tk, next)
}

func TestCheckHandBack_TwoCommitsWithOnePrefix(t *testing.T) {
	prefix := "abcdef1"
	x, y := prefix+strings.Repeat("a", 33), prefix+strings.Repeat("b", 33)
	said := []*model.Comment{
		{Report: &model.Report{State: model.ReportReadyForReview, Commits: []model.CommitRef{{SHA: x}, {SHA: x}}}},
		{ID: bson.NewObjectID(), Review: &model.Review{Verdict: model.ReviewBack, SHA: x}},
	}

	require.NoError(t, handBack(t, said, openAt(y), y), "the replacement, in full")
	require.ErrorContains(t, handBack(t, said, openAt(y), prefix), "report its full 40-character id")
	require.ErrorContains(t, handBack(t, said, openAt(x), x[:10]), "is not fixed", "a prefix of one is that commit")
	assert.NoError(t, handBack(t, said, "", "1234567"), "a prefix of none is a new commit")
}

func TestCheckHandBack_ABackWithoutACommit(t *testing.T) {
	report := &model.Comment{Report: &model.Report{State: model.ReportReadyForReview, Commits: []model.CommitRef{{SHA: "aaaaaaa1"}}}}
	back := func(takesBack string) []*model.Comment {
		r := &model.Review{Verdict: model.ReviewBack, TakesBack: takesBack}
		return []*model.Comment{report, {ID: bson.NewObjectID(), Review: r}}
	}

	require.NoError(t, handBack(t, back(""), "", "aaaaaaa1"))
	assert.ErrorContains(t, handBack(t, back("aaaaaaa1"), "", "aaaaaaa1"), "the back of aaaaaaa1 is not fixed")
}
