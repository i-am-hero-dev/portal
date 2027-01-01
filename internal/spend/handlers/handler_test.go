package handlers_test

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/spend/handlers"
	"iamhero.dev/internal/spend/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type oneTask struct{ t *taskmodel.Task }

func (o oneTask) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	if o.t == nil || id != o.t.ID.Hex() {
		return nil, errx.NotFound("task not found")
	}
	return o.t, nil
}

type spendReader struct{ calls int }

func (s *spendReader) ForTask(context.Context, bson.ObjectID) (*model.Spend, error) {
	s.calls++
	return &model.Spend{Sessions: eventmodel.TaskUsage{Sessions: 1, USD: 2}}, nil
}

func (s *spendReader) ReviewPrices(context.Context, bson.ObjectID) (map[string]model.ReviewPrice, error) {
	return nil, nil
}

func app(tasks oneTask, sp *spendReader) *fiber.App {
	a := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	handlers.New(tasks, sp).RegisterRoutes(a)
	return a
}

func TestRow_RendersForAVisibleTask(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	sp := &spendReader{}
	resp, err := app(oneTask{task}, sp).Test(httptest.NewRequest("GET", "/tasks/"+task.ID.Hex()+"/spend", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "$2.00")
}

func TestRow_TaskOutOfReachIsNotFoundAndSpendIsNotRead(t *testing.T) {
	sp := &spendReader{}
	resp, err := app(oneTask{}, sp).Test(httptest.NewRequest("GET", "/tasks/"+bson.NewObjectID().Hex()+"/spend", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
	assert.Zero(t, sp.calls)
}
