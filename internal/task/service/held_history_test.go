package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The rows of a list come without a status history. The history that is read
// with them tells that the work was handed over again, so the window of the back
// is over; a back that still stands is named beside the reason put on by hand.
func TestHolds_AHandOverEndsTheWindowOfARow(t *testing.T) {
	now := utc.Now()
	until, backAt := now.Add(48*time.Hour), now.Add(-time.Hour)
	byHand := model.HeldReason{Kind: model.HeldOther, Text: "the new laptop"}
	sentBack := model.StatusChange{From: model.StatusReview, To: model.StatusInProgress, ChangedAt: backAt}
	waits, ended := bson.NewObjectID(), bson.NewObjectID()
	row := func(id bson.ObjectID, history ...model.StatusChange) *model.Task {
		return &model.Task{ID: id, Status: model.StatusHold, HeldFrom: model.StatusInProgress, HeldBy: &byHand, StatusHistory: history}
	}
	back := func(id bson.ObjectID, window string) *model.Comment {
		return &model.Comment{ID: bson.NewObjectID(), TaskID: id, CreatedAt: backAt,
			Review: &model.Review{Verdict: model.ReviewBack, WaitsFor: &model.HeldReason{Kind: model.HeldWindow, Text: window, Until: &until}}}
	}
	verdicts, reader := mocks.NewReviewVerdicts(t), mocks.NewWaitReader(t)
	verdicts.EXPECT().FindReviewVerdicts(mock.Anything, mock.Anything).Return(
		[]*model.Comment{back(waits, "a week of numbers"), back(ended, "a day of numbers")}, nil)
	reader.EXPECT().FindWaitFields(mock.Anything, mock.Anything, mock.Anything).Return([]*model.Task{
		row(waits, sentBack),
		row(ended, sentBack,
			model.StatusChange{From: model.StatusInProgress, To: model.StatusReview, ChangedAt: now.Add(-time.Minute)},
			model.StatusChange{From: model.StatusReview, To: model.StatusInProgress, ChangedAt: now}),
	}, nil)
	reader.EXPECT().FindTaskStates(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil)
	svc := &CommentServiceImpl{
		storage: struct {
			task.CommentStorage
			*mocks.ReviewVerdicts
		}{mocks.NewCommentStorage(t), verdicts},
		taskStorage: struct {
			task.Storage
			*mocks.WaitReader
		}{mocks.NewStorage(t), reader},
	}

	got, err := svc.Holds(testCtx(), []*model.Task{row(waits), row(ended)})
	require.NoError(t, err)
	texts := func(id bson.ObjectID) (out []string) {
		require.NotNil(t, got[id])
		for _, r := range got[id].Reasons {
			out = append(out, r.Text)
		}
		return out
	}
	assert.ElementsMatch(t, []string{"the new laptop", "a week of numbers"}, texts(waits))
	assert.Equal(t, []string{"the new laptop"}, texts(ended))
}
