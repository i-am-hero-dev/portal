// Package view provides task Templ page rendering handlers.
package view

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
)

// RegisterInlineRoutes registers inline edit endpoints for title, description, type, priority, and status.
func (h *Handler) RegisterInlineRoutes(r fiber.Router) {
	r.Get("/tasks/:id/inline/title", h.displayTitle)
	r.Get("/tasks/:id/inline/title/edit", h.editTitle)
	r.Put("/tasks/:id/inline/title", h.saveTitle)
	r.Get("/tasks/:id/inline/desc", h.displayDesc)
	r.Get("/tasks/:id/inline/desc/edit", h.editDesc)
	r.Put("/tasks/:id/inline/desc", h.saveDesc)
	r.Get("/tasks/:id/inline/type", h.displayType)
	r.Get("/tasks/:id/inline/type/edit", h.editType)
	r.Put("/tasks/:id/inline/type", h.saveType)
	r.Get("/tasks/:id/inline/priority", h.displayPriority)
	r.Get("/tasks/:id/inline/priority/edit", h.editPriority)
	r.Put("/tasks/:id/inline/priority", h.savePriority)
	r.Get("/tasks/:id/inline/status", h.displayStatus)
	r.Get("/tasks/:id/inline/status/edit", h.editStatus)
	r.Put("/tasks/:id/inline/status", h.saveStatus)
	h.registerCloseRoutes(r) // HERO-249
}

// Inline edit handlers for title and description (moved from task_view_handler.go).

func (h *Handler) displayTitle(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskTitleDisplay(views.FromModel(t)))
}

func (h *Handler) editTitle(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskTitleEdit(views.FromModel(t)))
}

func (h *Handler) saveTitle(c fiber.Ctx) error {
	title := c.FormValue("title")
	t, err := h.svc.Update(c.Context(), c.Params("id"), &task.UpdateInput{Title: &title})
	if err != nil {
		return err
	}
	c.Set("HX-Trigger", "gtd-changed") // the list row (peek panel) shows it
	return renderTempl(c, views.TaskTitleDisplay(views.FromModel(t)))
}

func (h *Handler) displayDesc(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskDescDisplay(views.FromModel(t)))
}

func (h *Handler) editDesc(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskDescEdit(views.FromModel(t)))
}

// saveDesc stores the inline-edited description. The editor posts the text
// it was opened with ("original") so a stale editor cannot overwrite a newer
// description (an agent may update it while the editor is open, and the
// editor saves on blur): unchanged text is not written at all, and a
// description that changed since the editor opened is refused with 409.
func (h *Handler) saveDesc(c fiber.Ctx) error {
	// Browsers submit textarea newlines as CRLF and parse attribute values
	// with LF, so compare (and store) without CR.
	desc := noCR(c.FormValue("description"))
	original := noCR(c.FormValue("original"))
	current, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if desc == original {
		return renderTempl(c, views.TaskDescDisplay(views.FromModel(current)))
	}
	if noCR(current.Description) != original {
		return errx.Conflict("the description was changed by someone else while you were editing; copy your text and reload the page")
	}
	t, err := h.svc.Update(c.Context(), c.Params("id"), &task.UpdateInput{Description: &desc})
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskDescDisplay(views.FromModel(t)))
}

// Inline edit handlers for type and priority (Story 3.2).

func (h *Handler) displayType(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskTypeDisplay(views.FromModel(t)))
}

func (h *Handler) editType(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskTypeEdit(views.FromModel(t)))
}

func (h *Handler) saveType(c fiber.Ctx) error {
	typ := c.FormValue("type")
	input := &task.UpdateInput{Type: &typ}
	t, err := h.svc.Update(c.Context(), c.Params("id"), input)
	if err != nil {
		return err
	}
	c.Set("HX-Trigger", "gtd-changed") // the list row (peek panel) shows it
	return renderTempl(c, views.TaskTypeDisplay(views.FromModel(t)))
}

func (h *Handler) displayPriority(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskPriorityDisplay(views.FromModel(t)))
}

func (h *Handler) editPriority(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskPriorityEdit(views.FromModel(t)))
}

func (h *Handler) savePriority(c fiber.Ctx) error {
	p := c.FormValue("priority")
	input := &task.UpdateInput{Priority: &p}
	t, err := h.svc.Update(c.Context(), c.Params("id"), input)
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskPriorityDisplay(views.FromModel(t)))
}

// Inline edit handlers for status (Story 3.3).
