package web

import (
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// The rows of /all and /hold name what the task waits for.
func TestRows_NameWhatATaskWaitsFor(t *testing.T) {
	pid := bson.NewObjectID()
	x := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Title: "Waits", Status: taskmodel.StatusHold, HeldFrom: taskmodel.StatusInProgress}
	tasks := linkTasks{fakeTasks{tasks: []*taskmodel.Task{x}}}
	projects := fakeProjects{projects: []*projectmodel.Project{{ID: pid, Key: "A", Name: "Alpha"}}}
	g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	in, err := inbox.New(fakeThoughts{}, tasks, zap.NewNop())
	require.NoError(t, err)
	holds := mocks.NewHolds(t)
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(map[bson.ObjectID]*task.Held{x.ID: {Reasons: []taskmodel.HeldReason{
		{Kind: taskmodel.HeldOther, Text: "the new laptop"}, {Kind: taskmodel.HeldWindow, Text: "a week of numbers"},
	}}}, nil)
	app := fiber.New()
	New(g, tasks, projects, in, nil, zap.NewNop(), WithHolds(holds)).RegisterRoutes(app)

	for _, path := range []string{"/all", "/hold"} {
		code, body := get(t, app, path)
		require.Equal(t, 200, code, path)
		assert.Contains(t, body, "Waits", path)
		assert.Contains(t, body, "the new laptop", path)
		assert.Contains(t, body, "a week of numbers", path)
	}
}
