package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// The same words are put with different kinds: only the decision hold ends with the answer.
func TestPutOnHold_AnAgentSaysTheKind(t *testing.T) {
	agent := actor.Set(testCtx(), actor.Actor{ID: "t#claude", Type: actor.TypeAgent, Name: "claude"})
	prompt := &model.Comment{ID: bson.NewObjectID(), Type: model.CommentDecision, AuthorID: model.ReviewLimitAuthor, AuthorType: "agent", Body: "Accept, or keep going?"}
	yes := &model.Comment{ID: bson.NewObjectID(), Type: model.CommentDecision, AuthorID: "t#codex-run-1", AuthorType: "agent", Body: "Keep going", CreatedAt: prompt.CreatedAt.Add(1)}
	for _, reason := range []string{
		"Awaiting the decision round",
		"No deployment until the decision round is answered",
		"Decision round: waiting for deployment",
		"Waiting for the panel's answer",
	} {
		put := func(in task.HoldInput) (*model.Task, error) {
			tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusTodo}
			holds := decisionHolds{mocks.NewHolds(t), mocks.NewDecisions(t)}
			holds.decisionsMock.EXPECT().Decisions(mock.Anything, []bson.ObjectID{tk.ID}).Return(map[bson.ObjectID][]*model.Comment{tk.ID: {prompt}}, nil).Maybe()
			in.Text, in.Until = reason, "2099-01-01"
			return tk, (&TaskService{holds: holds}).applyHold(agent, tk, &task.UpdateInput{Hold: &in}, "")
		}

		tk, err := put(task.HoldInput{})
		require.ErrorIs(t, err, task.ErrHoldNoKind, reason)
		assert.Nil(t, tk.HeldBy, reason)

		tk, err = put(task.HoldInput{Kind: model.HeldOther})
		require.NoError(t, err, reason)
		assert.Equal(t, model.HeldOther, tk.HeldBy.Kind, reason)
		assert.Empty(t, tk.HeldBy.Ref, reason)

		tk, err = put(task.HoldInput{Kind: model.HeldDecision, Ref: prompt.ID.Hex()})
		require.NoError(t, err, reason)
		assert.True(t, model.DecisionWaits([]*model.Comment{prompt}, nil, tk.HeldBy.Ref, tk.HeldBy.By))
		assert.False(t, model.DecisionWaits([]*model.Comment{prompt, yes}, nil, tk.HeldBy.Ref, tk.HeldBy.By), "the answer ends it")
	}
}
