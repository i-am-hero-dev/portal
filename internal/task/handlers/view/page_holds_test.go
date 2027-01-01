package view_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/handlers/view"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// The task page names what the task waits for, the same reasons that the rows
// of the lists get.
func TestHold_ThePageNamesWhatTheTaskWaitsFor(t *testing.T) {
	x := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Title: "Waits", Status: model.StatusHold, HeldFrom: model.StatusInProgress}
	svc, holds := mocks.NewService(t), mocks.NewHolds(t)
	svc.EXPECT().GetByID(mock.Anything, x.ID.Hex()).Return(x, nil)
	svc.EXPECT().ListSubtasks(mock.Anything, x.ID.Hex()).Return(nil, nil)
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(map[bson.ObjectID]*task.Held{x.ID: {Reasons: []model.HeldReason{
		{Kind: model.HeldOther, Text: "the new laptop"}, {Kind: model.HeldWindow, Text: "a week of numbers"},
	}}}, nil)
	app := newApp()
	view.New(svc, nil, zap.NewNop()).WithHolds(holds).RegisterRoutes(app)

	code, body := ask(t, app, alice, "GET /tasks/"+x.ID.Hex(), "")
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, "the new laptop")
	assert.Contains(t, body, "a week of numbers")
}
