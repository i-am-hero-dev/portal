package view

import (
	"errors"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func partsApp(t *testing.T, tk *taskmodel.Task, cards func(fiber.Router)) *fiber.App {
	t.Helper()
	svc := mocks.NewService(t)
	svc.On("GetByID", mock.Anything, tk.ID.Hex()).Return(tk, nil).Maybe()
	svc.On("GetByID", mock.Anything, mock.Anything).Return(nil, errx.NotFound("task not found")).Maybe()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	cards(app)
	h, err := NewPartsHandler(svc, app.GetRoutes(true), zap.NewNop())
	require.NoError(t, err)
	h.RegisterRoutes(app)
	return app
}

// One answer holds every card of the group; the cards see the loaded task.
func TestParts_JoinsTheCardsOfAGroup(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-7"}
	id := tk.ID.Hex()
	app := partsApp(t, tk, func(r fiber.Router) {
		r.Get("/tasks/:id/tags", func(c fiber.Ctx) error {
			got, ok := task.Loaded(c.Context(), c.Params("id"))
			assert.True(t, ok)
			return c.SendString("<p>tags of " + got.Key + "</p>")
		})
		r.Get("/tasks/:id/source", func(c fiber.Ctx) error { return c.SendString("<p>source</p>") })
		r.Get("/tasks/:id/links", func(c fiber.Ctx) error { return c.SendString("<p>links</p>") })
	})
	code, body := navGet(t, app, "/tasks/"+id+"/parts/details")
	require.Equal(t, 200, code)
	assert.Equal(t, "<p>tags of DEMO-7</p><p>source</p>", body, "a card without a route is left out")

	code, _ = navGet(t, app, "/tasks/"+id+"/parts/bogus")
	assert.Equal(t, 404, code)
	code, body = navGet(t, app, "/tasks/"+bson.NewObjectID().Hex()+"/parts/details")
	assert.Equal(t, 404, code, "a task the caller cannot see")
	assert.NotContains(t, body, "tags")
}

// A card that fails leaves a place that asks for it alone.
func TestParts_AFailedCardAsksAlone(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-7"}
	id := tk.ID.Hex()
	app := partsApp(t, tk, func(r fiber.Router) {
		r.Get("/tasks/:id/tags", func(c fiber.Ctx) error {
			_ = c.SendString("half a card")
			return errors.New("no database")
		})
		r.Get("/tasks/:id/runs", func(c fiber.Ctx) error { return c.Status(503).SendString("busy") })
		r.Get("/tasks/:id/source", func(c fiber.Ctx) error { return c.SendString("<p>source</p>") })
	})
	code, body := navGet(t, app, "/tasks/"+id+"/parts/details")
	require.Equal(t, 200, code)
	assert.Contains(t, body, `<div id="task-tags" hx-get="/tasks/`+id+`/tags" hx-trigger="load" hx-swap="outerHTML" data-lazy-fail="Couldn&#39;t load the tags"></div>`)
	assert.Contains(t, body, `<div id="task-runs" hx-get="/tasks/`+id+`/runs" hx-trigger="load"`)
	assert.Contains(t, body, "<p>source</p>")
	assert.NotContains(t, body, "half a card")
	assert.NotContains(t, body, "busy")
}

// The group calls the card's handler itself, so a middleware of the route
// would be skipped: such a route is refused at the start.
func TestParts_RefusesARouteWithMiddleware(t *testing.T) {
	app := fiber.New()
	ok := func(c fiber.Ctx) error { return c.Next() }
	app.Get("/tasks/:id/tags", ok, ok)
	_, err := NewPartsHandler(mocks.NewService(t), app.GetRoutes(true), zap.NewNop())
	require.ErrorContains(t, err, "tags")
}
