package view

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
)

// TabBadges counts what is new on the tabs of a task page and marks the
// open tab as seen (service.TabBadges).
type TabBadges interface {
	Badges(ctx context.Context, taskID, taskKey, active string, mark bool) (map[string]int, error)
}

// TabNavHandler serves the room tab of the task page card and the tab nav
// with its badges.
type TabNavHandler struct {
	tasks  task.Service
	badges TabBadges
}

// NewTabNavHandler creates the handler. badges may be nil (the store of
// seen tabs could not start): the tabs still work, with no counts.
func NewTabNavHandler(tasks task.Service, badges TabBadges) *TabNavHandler {
	return &TabNavHandler{tasks: tasks, badges: badges}
}

// RegisterRoutes registers the routes on a protected group.
func (h *TabNavHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/tab/room", h.tabRoom)
	r.Get("/tasks/:id/tab/nav", h.nav)
}

// tabRoom is the card with the room tab open; the room panel itself loads
// into it from the room domain's route.
func (h *TabNavHandler) tabRoom(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskTabsSection(views.FromModel(t), "room"))
}

// nav answers the tab nav with badges. It marks the open tab as seen, so a
// tab the owner is looking at never counts its own news, unless mark=0: the
// first nav of the room tab, sent before the room log is on screen (the log
// marks it once it loaded). A task the caller cannot see is 404 before
// anything is marked.
func (h *TabNavHandler) nav(c fiber.Ctx) error {
	active := c.Query("active")
	if !views.IsTaskTab(active) {
		return errx.Validation("unknown tab")
	}
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	item := views.FromModel(t)
	var badges map[string]int
	if h.badges != nil {
		if badges, err = h.badges.Badges(c.Context(), item.ID, item.Key, active, c.Query("mark") != "0"); err != nil {
			return err
		}
	}
	return renderTempl(c, views.TaskTabNav(item, active, badges))
}
