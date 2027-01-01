package handlers_test

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/testtrain/handlers"
	"iamhero.dev/internal/testtrain/handlers/mocks"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

func TestOutput_OnlyForSomebodyWhoSeesATaskOfIt(t *testing.T) {
	hidden, seen := bson.NewObjectID(), bson.NewObjectID()
	job, id := &testtrain.Job{TaskIDs: []bson.ObjectID{hidden, seen}, Kind: "browser", Repo: "acme/shop", SHA: "c0ffee", State: testtrain.Failed, Log: "<script>alert(1)</script>"}, bson.NewObjectID().Hex()
	jobs, tasks := mocks.NewJobs(t), mocks.NewTasks(t)
	jobs.EXPECT().Job(mock.Anything, id).Return(job, nil).Twice()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
	(&handlers.Handler{Tasks: tasks, Jobs: jobs}).RegisterRoutes(app)
	get := func() (int, string, string) {
		resp, err := app.Test(httptest.NewRequest("GET", "/test-jobs/"+id, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, "nosniff", map[bool]string{true: resp.Header.Get("X-Content-Type-Options"), false: "nosniff"}[resp.StatusCode == 200])
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(body)
	}
	tasks.EXPECT().GetByID(mock.Anything, hidden.Hex()).Return(nil, errx.NotFound("task not found")).Twice()
	unseen := tasks.EXPECT().GetByID(mock.Anything, seen.Hex()).Return(nil, errx.NotFound("task not found")).Once()
	code, _, body := get()
	assert.Equal(t, 404, code)
	assert.NotContains(t, body, "script")
	tasks.EXPECT().GetByID(mock.Anything, seen.Hex()).Return(&taskmodel.Task{}, nil).Once().NotBefore(unseen)
	code, kind, body := get()
	assert.Equal(t, 200, code)
	assert.Equal(t, "text/plain; charset=utf-8", kind)
	assert.Contains(t, body, "browser tests of acme/shop at c0ffee: failed\n\n<script>")
}
