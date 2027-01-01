package reaction_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// The record does not wait for the verdict and cannot be read to say why: the caller still
// has to handle it as a review that is over.
func TestAskedSettle_AFailedReReadIsNotWaiting(t *testing.T) {
	task, down := bson.NewObjectID(), errors.New("no database")
	rs := askedOne(task, "no verdict", false)
	records, store := mocks.NewAskedRecords(t), mocks.NewSettler(t)
	store.EXPECT().Get(mock.Anything, rs[0].ID).Return(&rs[0], nil).Once()
	records.EXPECT().AnswerLate(mock.Anything, rs[0].ID, rs[0].Attempts[0].RunID, mock.Anything).Return(false, nil).Once()
	records.EXPECT().Requests(mock.Anything, task).Return(nil, down).Once()
	q := reaction.RequestOf(rs, rs[0].Attempts[0].RunID.Hex())
	require.NotNil(t, q)
	q.Record.TaskID = task

	err := reaction.Asked{Records: records, Verdicts: &reaction.Verdicts{Store: store}}.Settle(t.Context(), q, &taskmodel.Review{Verdict: taskmodel.ReviewBack}, 0)

	require.ErrorIs(t, err, reaction.ErrUnread)
	require.ErrorIs(t, err, reaction.ErrNotWaiting)
	require.ErrorIs(t, err, down)
	assert.NotErrorIs(t, err, reaction.ErrReplaced)
}

// The sweep took the late answer before a newer commit came: the hub is not told "replaced".
func TestAskedSettle_ALateAnswerTakenBeforeIsNotReplaced(t *testing.T) {
	rs, comment := askedOne(bson.NewObjectID(), "no verdict", false), bson.NewObjectID()
	records, store := mocks.NewAskedRecords(t), mocks.NewSettler(t)
	store.EXPECT().Get(mock.Anything, rs[0].ID).Return(&rs[0], nil).Once()
	records.EXPECT().AnswerLate(mock.Anything, rs[0].ID, rs[0].Attempts[0].RunID, comment).Return(true, nil).Once()
	q := reaction.RequestOf(rs, rs[0].Attempts[0].RunID.Hex())
	require.NotNil(t, q)
	q.Comment = comment

	err := reaction.Asked{Records: records, Verdicts: &reaction.Verdicts{Store: store}}.Settle(t.Context(), q, &taskmodel.Review{Verdict: taskmodel.ReviewBack}, 0)

	require.ErrorIs(t, err, reaction.ErrNotWaiting)
	assert.NotErrorIs(t, err, reaction.ErrReplaced)
}
