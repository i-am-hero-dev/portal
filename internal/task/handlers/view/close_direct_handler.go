package view

import (
	"context"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// WithComments lets a direct close post its explanation as a comment
// (HERO-249). Without it the explanation still lands in the status history.
func (h *Handler) WithComments(c task.CommentService) *Handler {
	h.comments = c
	return h
}

// registerCloseRoutes registers the "close as done…" form of the task page.
func (h *Handler) registerCloseRoutes(r fiber.Router) {
	r.Get("/tasks/:id/close-direct", h.closeForm)
	r.Get("/tasks/:id/close-direct/cancel", h.closeCancel)
	r.Post("/tasks/:id/close-direct", h.closeSubmit)
}

// closeForm opens the inline form.
func (h *Handler) closeForm(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskCloseForm(views.FromModel(t), "", "", false))
}

// closeCancel puts the "close as done…" link back.
func (h *Handler) closeCancel(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskCloseControl(views.FromModel(t)))
}

// closeSubmit closes the task to done. A refusal (short explanation, open
// dependencies, ...) is an errx error: the hub puts it in X-Error and app.js
// shows it on top of the form. Open subtasks are the one soft stop: the
// form comes back with the message and a "close anyway" box.
func (h *Handler) closeSubmit(c fiber.Ctx) error {
	why := c.FormValue("why")
	_, err := h.closeDirect(c.Context(), c.Params("id"), why, c.FormValue("confirm") == "1")
	var open *task.OpenSubtasksError
	if errors.As(err, &open) {
		cur, gerr := h.svc.GetByID(c.Context(), c.Params("id"))
		if gerr != nil {
			return gerr
		}
		return renderTempl(c, views.TaskCloseForm(views.FromModel(cur), why, open.Error(), true))
	}
	if err != nil {
		return err
	}
	// Status, history, comments, sidebar counts all change: redraw the page.
	c.Set("HX-Refresh", "true")
	return c.SendString("")
}

// closeDirect asks the service to close the task and then posts the
// explanation as a comment. The comment comes second on purpose: a refused
// close must leave no comment behind. If the comment fails the task stays
// closed (the reason is in its history) and the failure is logged.
func (h *Handler) closeDirect(ctx context.Context, id, why string, confirm bool) (*taskmodel.Task, error) {
	done := taskmodel.StatusDone
	t, err := h.svc.Update(ctx, id, &task.UpdateInput{
		Status: &done, Reason: &why, CloseDirect: true, CloseWithOpenSubtasks: confirm,
	})
	if err != nil {
		return nil, err
	}
	if h.comments != nil {
		body := "Closed directly by the owner, review skipped.\n\n" + strings.TrimSpace(why)
		if _, cerr := h.comments.Create(ctx, id, body); cerr != nil {
			h.log.Error("comment on direct close", zap.String("task", t.Key), zap.Error(cerr))
		}
	}
	return t, nil
}

// needsDirectClose reports whether moving cur to done is not a normal step
// of the project's workflow, so the status editor's "Done…" must take the
// direct-close path (explanation required, auto transitions).
func (h *Handler) needsDirectClose(ctx context.Context, cur *taskmodel.Task) (bool, error) {
	if cur.Status == taskmodel.StatusDone {
		return false, nil
	}
	if cur.Status == taskmodel.StatusCancelled || cur.Status == taskmodel.StatusSomeday {
		return true, nil
	}
	proj, err := h.projectSvc.GetByID(ctx, cur.ProjectID.Hex())
	if err != nil {
		return false, err
	}
	wf := proj.Settings.StatusWorkflow
	if wf == nil {
		wf = taskmodel.DefaultWorkflow()
	}
	return !wf.IsValidTransition(cur.Status, taskmodel.StatusDone), nil
}
