package wire

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/epicqa/wire/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// A gap question that was added is announced with the epic as it is now, so an open page
// and the listeners of task events learn of it; one that was refused is not.
func TestFilingTasks_ANewGapQuestionIsAnnounced(t *testing.T) {
	ctx, epicID := t.Context(), bson.NewObjectID()
	q := &taskmodel.Question{ID: "Q1", Text: "May a member edit a price?", Gap: "DEMO-1/gap/S1/who"}
	epic := &taskmodel.Task{ID: epicID, Key: "DEMO-1", Questions: []taskmodel.Question{*q}}
	creator, store := mocks.NewCreator(t), mocks.NewGapStore(t)
	tasks := filingTasks{creator, store, zap.NewNop()}

	store.EXPECT().AddGapQuestion(ctx, epicID, 0, q).Return(true, nil).Once()
	store.EXPECT().FindByIDWithDeleted(ctx, epicID).Return(epic, nil).Once()
	// The list is read when it is announced: the epic is the mock's own object.
	creator.EXPECT().QuestionsChanged(ctx, epic).Run(func(_ context.Context, told *taskmodel.Task) {
		require.Len(t, told.Questions, 1)
		assert.Equal(t, "Q1", told.Questions[0].ID)
	}).Once()

	ok, err := tasks.AddGapQuestion(ctx, epicID, 0, q)
	require.NoError(t, err)
	require.True(t, ok)

	store.EXPECT().AddGapQuestion(ctx, epicID, 0, q).Return(false, nil).Once() // the same again
	ok, err = tasks.AddGapQuestion(ctx, epicID, 0, q)
	require.NoError(t, err)
	assert.False(t, ok, "refused: nothing is read and nothing announced")
}

func TestFilingTasks_AnUnreadEpicLosesOnlyTheEvent(t *testing.T) {
	ctx, epicID, q := t.Context(), bson.NewObjectID(), &taskmodel.Question{ID: "Q1"}
	store := mocks.NewGapStore(t)
	store.EXPECT().AddGapQuestion(ctx, epicID, 0, q).Return(true, nil).Once()
	store.EXPECT().FindByIDWithDeleted(ctx, epicID).Return(nil, errors.New("no answer")).Once()

	ok, err := filingTasks{mocks.NewCreator(t), store, zap.NewNop()}.AddGapQuestion(ctx, epicID, 0, q)
	require.NoError(t, err)
	assert.True(t, ok, "the question is stored")
}
