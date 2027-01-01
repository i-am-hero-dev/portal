package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier/handlers"
	"iamhero.dev/pkg/errx"
)

type fakePredict struct {
	status  string
	busy    bool
	started int
}

func (f *fakePredict) Status(context.Context, string) (text string, busy bool, err error) {
	return f.status, f.busy, nil
}
func (f *fakePredict) Predict(context.Context, *taskmodel.Task) error { f.started++; return nil }

func predictApp(t *testing.T, task *taskmodel.Task, p *fakePredict) *fiber.App {
	t.Helper()
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO", Name: "Hero"}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	h := handlers.New(&fakeSets{}, fakeProjects{proj}, zap.NewNop()).WithTasks(fakeTasks{task}, &fakeValues{hasRepo: true})
	if p != nil {
		h.WithPredictions(p)
	}
	h.RegisterRoutes(app)
	return app
}

func TestTaskBlock_PredictionLineAndButton(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	p := &fakePredict{status: "not predicted: describe the task"}
	app := predictApp(t, task, p)
	code, body := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "describe the task")
	assert.Contains(t, body, `hx-post="/tasks/`+task.ID.Hex()+`/tier/predict"`)

	code, _ = do(t, app, http.MethodPost, "/tasks/"+task.ID.Hex()+"/tier/predict", nil)
	assert.Equal(t, 200, code)
	assert.Equal(t, 1, p.started)
}

// While the run works the block polls itself, so it does not sit on "reading".
func TestTaskBlock_PollsWhileThePredictionRuns(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	_, body := do(t, predictApp(t, task, &fakePredict{status: "the model is reading the task", busy: true}), http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.Contains(t, body, "every 3s")
	_, body = do(t, predictApp(t, task, &fakePredict{status: "split accepted"}), http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.NotContains(t, body, "every 3s")
}

// With the prediction off the block has no line, no button and no route.
func TestTaskBlock_NoPredictionNoButton(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	app := predictApp(t, task, nil)
	_, body := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.NotContains(t, body, "PREDICT AGAIN")
	code, _ := do(t, app, http.MethodPost, "/tasks/"+task.ID.Hex()+"/tier/predict", nil)
	assert.NotEqual(t, 200, code, "the route is not mounted")
}

// The status carries text derived from a model answer: it must come out as text.
func TestTaskBlock_PredictionStatusIsEscaped(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	p := &fakePredict{status: `no prediction: tier "<img src=x onerror=alert(1)>" <script>alert(1)</script> [x](javascript:alert(1))`}
	_, body := do(t, predictApp(t, task, p), http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	require.Contains(t, body, "no prediction")
	assert.NotContains(t, body, "<img src=x")
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, `href="javascript`)
}
