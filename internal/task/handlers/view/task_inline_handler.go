// Package view provides task Templ page rendering handlers.
package view

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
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

func (h *Handler) displayStatus(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskStatusDisplay(views.FromModel(t)))
}

func (h *Handler) editStatus(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	proj, err := h.projectSvc.GetByID(c.Context(), t.ProjectID.Hex())
	if err != nil {
		return err
	}
	wf := proj.Settings.StatusWorkflow
	if wf == nil {
		wf = taskmodel.DefaultWorkflow()
	}
	allowedStatuses := wf.Transitions[t.Status]
	switch t.Status {
	case taskmodel.StatusCancelled, taskmodel.StatusSomeday:
		// Reactivation: a cancelled task may return to any workflow status,
		// and a someday idea is promoted to any of them (HERO-147).
		allowedStatuses = wf.Statuses
	case taskmodel.StatusDone:
		// Reopen (HERO-130): a person may take a done task back to any open
		// status in one step, e.g. when it was closed with subtasks still open.
		allowedStatuses = reopenTargets(wf)
	}
	return renderTempl(c, views.TaskStatusEdit(views.FromModel(t), allowedStatuses))
}

func (h *Handler) saveStatus(c fiber.Ctx) error {
	status := c.FormValue("status")
	reason := c.FormValue("reason") // required for "cancelled" (and someday from started work), optional note for "done"
	// A person in the web UI may close a task to done from any status
	// (finished it outside the flow), and reopen a done task to any status
	// (HERO-130); dependencies are still enforced.
	cur, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	input := &task.UpdateInput{
		Status: &status, Reason: &reason, Checkoff: status == taskmodel.StatusDone || cur.Status == taskmodel.StatusDone,
		CloseWithOpenSubtasks: c.FormValue("confirm") == "1",
		HandOverUnreported:    c.FormValue("confirm") == "1",
	}
	// "Done…" from a status where done is not the next workflow step is the
	// owner's direct close (HERO-249): explanation required, auto transitions.
	direct := false
	if status == taskmodel.StatusDone {
		if direct, err = h.needsDirectClose(c.Context(), cur); err != nil {
			return err
		}
	}
	var t *taskmodel.Task
	if direct {
		t, err = h.closeDirect(c.Context(), c.Params("id"), reason, input.CloseWithOpenSubtasks)
	} else {
		t, err = h.svc.Update(c.Context(), c.Params("id"), input)
	}
	var open *task.OpenSubtasksError
	if errors.As(err, &open) {
		// Ask first (HERO-131): same form, the open subtasks named, and a
		// "Close anyway" that resends the choice with confirm=1.
		return renderTempl(c, views.TaskStatusConfirm(views.FromModel(cur), status, reason, open.Error(), "Close anyway", "Keep open"))
	}
	var unrep *task.UnreportedScenariosError
	if errors.As(err, &unrep) {
		// Soft stop (HERO-142): the same confirm, worded for a hand-over.
		return renderTempl(c, views.TaskStatusConfirm(views.FromModel(cur), status, reason, unrep.Error()+" — hand over anyway?", "Hand over anyway", "Not yet"))
	}
	if err != nil {
		return err
	}
	// Status moves counts in the sidebar and lines in the activity log.
	c.Set("HX-Trigger", "gtd-changed")
	return renderTempl(c, views.TaskStatusDisplay(views.FromModel(t)))
}

// reopenTargets are the statuses a done task can go back to: every workflow
// status except done, in workflow order.
func reopenTargets(wf *taskmodel.StatusWorkflow) []string {
	out := make([]string, 0, len(wf.Statuses))
	for _, st := range wf.Statuses {
		if st != taskmodel.StatusDone {
			out = append(out, st)
		}
	}
	return out
}

// noCR drops carriage returns so CRLF and LF text compare equal.
func noCR(s string) string { return strings.ReplaceAll(s, "\r", "") }
