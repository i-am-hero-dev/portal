package handlers

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type desk struct {
	task *taskmodel.Task
	read int
}

func (d *desk) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	if d.task.ID.Hex() != id {
		return nil, errx.NotFound("task not found")
	}
	return d.task, nil
}

func (d *desk) ByTask(context.Context, bson.ObjectID) ([]reaction.Record, error) {
	d.read++
	return []reaction.Record{{Review: "check", SHA: "1a2b3c4d", State: reaction.StateOK}}, nil
}

func TestRow_OnlyForATaskTheCallerSees(t *testing.T) {
	d := &desk{task: &taskmodel.Task{ID: bson.NewObjectID()}}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
	(&Handler{Tasks: d, Records: d}).RegisterRoutes(app)

	resp, err := app.Test(httptest.NewRequest("GET", "/tasks/"+bson.NewObjectID().Hex()+"/reactions", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
	assert.Zero(t, d.read)

	resp, err = app.Test(httptest.NewRequest("GET", "/tasks/"+d.task.ID.Hex()+"/reactions", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Contains(t, string(body), "1a2b3c4d")
	assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
}
