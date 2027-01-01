// Package view serves the room panel of the task and project pages: the
// log, the members and the owner's post field. The room is the key of the
// task or project the page is about, so the page never names a room itself.
package view

import (
	"context"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/internal/room/views"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// logLines is how many of the newest lines the panel shows.
const logLines = 100

// Rooms is the part of the room service the panel needs.
type Rooms interface {
	Read(ctx context.Context, in *room.ReadInput) ([]model.Line, error)
	Members(ctx context.Context, name string) ([]model.Member, error)
	PostAsOwner(ctx context.Context, in *room.OwnerInput) (*model.Line, *model.Delivery, error)
	RetryOwnerLine(ctx context.Context, name, lineID string) (*model.Delivery, error)
}

// Tasks finds the task a page is about; a task outside the caller's areas
// is NotFound, so its room is not served either.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Projects is the same for the project page.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// Handler renders and posts to the room panel.
type Handler struct {
	rooms    Rooms
	tasks    Tasks
	projects Projects
	log      *zap.Logger
}

// New creates the handler.
func New(rooms Rooms, tasks Tasks, projects Projects, log *zap.Logger) *Handler {
	return &Handler{rooms: rooms, tasks: tasks, projects: projects, log: log}
}

// roomRef is the room a request is about and the URL prefix of its routes.
type roomRef struct {
	name, base string
}

// RegisterRoutes registers the routes on a protected group. The same four
// exist under /tasks/:id and /projects/:id: the panel, its live part, the
// owner's post, and the retry of a post some members missed.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/room", h.panel(h.taskRoom))
	r.Get("/tasks/:id/room/log", h.logPart(h.taskRoom))
	r.Post("/tasks/:id/room/post", h.post(h.taskRoom))
	r.Post("/tasks/:id/room/retry/:line", h.retry(h.taskRoom))
	r.Get("/projects/:id/room", h.panel(h.projectRoom))
	r.Get("/projects/:id/room/log", h.logPart(h.projectRoom))
	r.Post("/projects/:id/room/post", h.post(h.projectRoom))
	r.Post("/projects/:id/room/retry/:line", h.retry(h.projectRoom))
}

// taskRoom is the room #<TASK_KEY> of the task in the URL.
func (h *Handler) taskRoom(c fiber.Ctx) (roomRef, error) {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return roomRef{}, err
	}
	return roomRef{name: t.Key, base: "/tasks/" + t.ID.Hex() + "/room"}, nil
}

// projectRoom is the room #<PROJECT_KEY> of the project in the URL.
func (h *Handler) projectRoom(c fiber.Ctx) (roomRef, error) {
	p, err := h.projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return roomRef{}, err
	}
	return roomRef{name: p.Key, base: "/projects/" + p.ID.Hex() + "/room"}, nil
}

// data loads the newest lines and the members. Members are secondary to the
// log: a failure is logged and the panel says the members could not be
// loaded (never "no session is listening") rather than showing no log.
func (h *Handler) data(c fiber.Ctx, ref roomRef) (views.PanelData, error) {
	lines, err := h.rooms.Read(c.Context(), &room.ReadInput{Room: ref.name, Limit: logLines})
	if err != nil {
		return views.PanelData{}, err
	}
	members, err := h.rooms.Members(c.Context(), ref.name)
	unknown := err != nil
	if unknown {
		logctx.L(c.Context(), h.log).Warn("room members", zap.String("room", ref.name), zap.Error(err))
		members = nil
	}
	d := views.NewPanelData(ref.name, ref.base, lines, members)
	d.MembersUnknown = unknown
	return d, nil
}

// panel serves the whole panel the page loads lazily.
func (h *Handler) panel(find func(fiber.Ctx) (roomRef, error)) fiber.Handler {
	return h.render(find, views.Panel)
}

// logPart serves only the live part, which refreshes on a push.
func (h *Handler) logPart(find func(fiber.Ctx) (roomRef, error)) fiber.Handler {
	return h.render(find, views.Live)
}

func (h *Handler) render(find func(fiber.Ctx) (roomRef, error), comp func(views.PanelData) templ.Component) fiber.Handler {
	return func(c fiber.Ctx) error {
		ref, err := find(c)
		if err != nil {
			return err
		}
		d, err := h.data(c, ref)
		if err != nil {
			return err
		}
		embedded(c, &d, ref)
		c.Set("Content-Type", "text/html; charset=utf-8")
		return comp(d).Render(c.Context(), c)
	}
}

// post says the owner's text in the room. Only a request made by htmx from
// the page passes: a form posted from another site cannot set HX-Request, so
// the session cookie alone is not enough to make the hub hand text to every
// member session. A bad text is a 422 that app.js shows above the field.
// The answer is the refreshed log plus, out of band, the delivery line
// under the field: a stored line is not taken for a delivered one.
func (h *Handler) post(find func(fiber.Ctx) (roomRef, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Get("HX-Request") != "true" {
			return errx.Forbidden("post from the room panel of the page")
		}
		ref, err := find(c)
		if err != nil {
			return err
		}
		text, err := model.CleanText(c.FormValue("text"))
		if err != nil {
			return err
		}
		_, dlv, err := h.rooms.PostAsOwner(c.Context(), &room.OwnerInput{Room: ref.name, Text: text})
		if err != nil {
			return err
		}
		d, err := h.data(c, ref)
		if err != nil {
			return err
		}
		embedded(c, &d, ref)
		c.Set("Content-Type", "text/html; charset=utf-8")
		if err = views.Live(d).Render(c.Context(), c); err != nil {
			return err
		}
		return views.StatusOOB(views.NewStatus(ref.base, dlv)).Render(c.Context(), c)
	}
}

// retry sends an owner line again to the members that missed it and
// answers with the new delivery line. Same HX-Request guard as post.
func (h *Handler) retry(find func(fiber.Ctx) (roomRef, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Get("HX-Request") != "true" {
			return errx.Forbidden("retry from the room panel of the page")
		}
		ref, err := find(c)
		if err != nil {
			return err
		}
		dlv, err := h.rooms.RetryOwnerLine(c.Context(), ref.name, c.Params("line"))
		if err != nil {
			return err
		}
		c.Set("Content-Type", "text/html; charset=utf-8")
		return views.Status(views.NewStatus(ref.base, dlv)).Render(c.Context(), c)
	}
}

// embedded marks the panel data as the room tab of the task page card
// (embed=1: the panel, its live refresh and the owner's post). The answer
// then raises room-shown-<room>: the task page marks its room tab seen on
// it, so only a log that really reached the page clears the unread count.
func embedded(c fiber.Ctx, d *views.PanelData, ref roomRef) {
	d.Embed = c.Query("embed") == "1"
	if d.Embed {
		c.Set("HX-Trigger", "room-shown-"+ref.name)
	}
}
