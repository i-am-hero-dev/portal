package view

import (
	"fmt"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// PartsHandler answers several cards of the task page in one request. The
// cards belong to many packages, so it runs the handler of each card's own
// route, one after another, and joins the answers.
type PartsHandler struct {
	tasks  task.Service
	routes map[string]fiber.Handler // by Part.Path
	log    *zap.Logger
}

// NewPartsHandler finds the cards' handlers among the registered routes, so it
// is made after them. A card without a route (its feature is off in this hub)
// is left out and named in the log. A route with a middleware of its own is
// refused: the group would skip it. A middleware set for a part of the paths
// (Use with a prefix) is skipped too; the cards have none.
func NewPartsHandler(tasks task.Service, routes []fiber.Route, log *zap.Logger) (*PartsHandler, error) {
	h := &PartsHandler{tasks: tasks, routes: map[string]fiber.Handler{}, log: log}
	for _, parts := range views.PartGroups() {
		for _, p := range parts {
			for i := range routes {
				if routes[i].Method != fiber.MethodGet || routes[i].Path != p.URL(":id") {
					continue
				}
				if len(routes[i].Handlers) != 1 {
					return nil, fmt.Errorf("task page part %s: want one handler, got %d", p.Path, len(routes[i].Handlers))
				}
				h.routes[p.Path] = routes[i].Handlers[0]
			}
			if _, ok := h.routes[p.Path]; !ok {
				log.Warn("task page part has no route", zap.String("part", p.Path))
			}
		}
	}
	return h, nil
}

// RegisterRoutes registers the route on a protected group.
func (h *PartsHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/parts/:group", h.show)
}

// show loads the task once for all cards. A card that fails does not take the
// others with it: its place asks for it again alone.
func (h *PartsHandler) show(c fiber.Ctx) error {
	parts, ok := views.PartGroups()[c.Params("group")]
	if !ok {
		return errx.NotFound("no such part of the task page")
	}
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	c.SetContext(task.WithLoaded(c.Context(), t))
	var page []byte
	for _, p := range parts {
		render, ok := h.routes[p.Path]
		if !ok {
			continue
		}
		err := render(c)
		if status := c.Response().StatusCode(); err == nil && status != fiber.StatusOK {
			err = fmt.Errorf("status %d", status)
		}
		if err != nil {
			logctx.L(c.Context(), h.log).Warn("task page part failed", zap.String("part", p.Path), zap.Error(err))
			c.Response().ResetBody()
			if err := renderTempl(c.Status(fiber.StatusOK), views.PartAlone(p, t.ID.Hex())); err != nil {
				return err
			}
		}
		page = append(page, c.Response().Body()...)
		c.Response().ResetBody()
	}
	return c.Send(page)
}
