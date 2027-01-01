// Package view — source_handler.go serves the source row of the task page:
// show, edit form, save, clear. Writes go through task.Service.Update, which
// validates the whole source (schemes, limits, kind) and publishes
// task.updated like any other change.
package view

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/actor"
)

// SourceHandler renders and edits where a task came from.
type SourceHandler struct {
	taskSvc task.Service
}

// NewSourceHandler creates the source row handler.
func NewSourceHandler(taskSvc task.Service) *SourceHandler {
	return &SourceHandler{taskSvc: taskSvc}
}

// RegisterRoutes registers the source routes on a protected group.
func (h *SourceHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/source", h.show)
	r.Get("/tasks/:id/source/edit", h.edit)
	r.Post("/tasks/:id/source", h.save)
	r.Delete("/tasks/:id/source", h.clear)
}

// show renders the row; the task page loads it lazily like the links panel.
func (h *SourceHandler) show(c fiber.Ctx) error {
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.SourcePanel(views.NewSourceData(t, actor.OwnerOr(c.Context(), t.TenantID))))
}

// edit renders the form prefilled with the stored source.
func (h *SourceHandler) edit(c fiber.Ctx) error {
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.SourceForm(views.NewSourceData(t, actor.OwnerOr(c.Context(), t.TenantID))))
}

// save replaces the source with the submitted form. A bad value (unsafe URL,
// unreadable offset or date, too long text) comes back as a 422 whose
// message app.js shows at the top of the form; the form stays as typed.
func (h *SourceHandler) save(c fiber.Ctx) error {
	at, err := model.ParseSourceTime(c.FormValue("at"))
	if err != nil {
		return err
	}
	offset, err := model.ParseOffset(c.FormValue("offset"))
	if err != nil {
		return err
	}
	src := &model.Source{
		Kind: c.FormValue("kind"), Title: c.FormValue("title"), At: at, Offset: offset,
		Quote: c.FormValue("quote"), URL: c.FormValue("url"), Note: c.FormValue("note"),
	}
	return h.write(c, &task.UpdateInput{Source: src})
}

// clear removes the source.
func (h *SourceHandler) clear(c fiber.Ctx) error {
	return h.write(c, &task.UpdateInput{ClearSource: true})
}

// write applies the update and re-renders the row from the stored result.
func (h *SourceHandler) write(c fiber.Ctx, in *task.UpdateInput) error {
	t, err := h.taskSvc.Update(c.Context(), c.Params("id"), in)
	if err != nil {
		return err
	}
	return renderTempl(c, views.SourcePanel(views.NewSourceData(t, actor.OwnerOr(c.Context(), t.TenantID))))
}
