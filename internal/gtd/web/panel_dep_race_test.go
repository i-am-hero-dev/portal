package web

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
)

// An agent adds a dependency while the panel saves its own: the save is made
// again from the newer list, so both stay.
func TestPanelAddDep_KeepsWhatAnAgentAdded(t *testing.T) {
	x := &taskmodel.Task{ID: bson.NewObjectID()}
	mine, theirs := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-2"}, bson.NewObjectID()
	svc := mocks.NewService(t)
	svc.EXPECT().GetByKey(mock.Anything, "DEMO-2").Return(mine, nil)
	svc.EXPECT().GetByID(mock.Anything, x.ID.Hex()).Return(x, nil).Once()
	svc.EXPECT().Update(mock.Anything, x.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return len(in.DependsOn) == 1
	})).Return(nil, task.ErrTaskChanged).Once()
	svc.EXPECT().GetByID(mock.Anything, x.ID.Hex()).Return(&taskmodel.Task{ID: x.ID, DependsOn: []bson.ObjectID{theirs}}, nil).Once()
	var saved []string
	svc.EXPECT().Update(mock.Anything, x.ID.Hex(), mock.Anything).Run(func(_ context.Context, _ string, in *task.UpdateInput) {
		saved = in.DependsOn
	}).Return(x, nil).Once()
	// The answer is the panel, which this app cannot draw; the save is what counts.
	svc.EXPECT().GetByID(mock.Anything, x.ID.Hex()).Return(nil, task.ErrTaskNotFound).Maybe()

	app := fiber.New()
	New(nil, svc, nil, nil, nil, zap.NewNop()).RegisterRoutes(app)
	req := httptest.NewRequest("POST", "/tasks/"+x.ID.Hex()+"/gtd/deps", strings.NewReader("key=demo-2"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.ElementsMatch(t, []string{theirs.Hex(), mine.ID.Hex()}, saved)
}
