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
	"iamhero.dev/pkg/logctx"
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
	return renderTempl(c, views.TaskCloseForm(views.FromModel(t), views.CloseForm{}))
}

// closeCancel puts the "close as done…" link back.
func (h *Handler) closeCancel(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskCloseControl(views.FromModel(t)))
}

// closeSubmit closes the task to done. A refusal is an errx error that app.js shows above
// the form; open subtasks and QA findings bring the form back with them, to be confirmed.
func (h *Handler) closeSubmit(c fiber.Ctx) error {
	why := c.FormValue("why")
	confirm, shown := c.FormValue("confirm") == "1", shownFindings(c)
	_, err := h.closeDirect(c.Context(), c.Params("id"), why, confirm, shown)
	var open *task.OpenSubtasksError
	msg, blockers, qa := qaRefusal(err, shown)
	if errors.As(err, &open) {
		msg, blockers = open.Error(), shown
	}
	if qa || open != nil {
		cur, gerr := h.svc.GetByID(c.Context(), c.Params("id"))
		if gerr != nil {
			return gerr
		}
		if qa {
			asksAgain(c)
		}
		return renderTempl(c, views.TaskCloseForm(views.FromModel(cur), views.CloseForm{Why: why, Msg: msg,
			AskOpen: open != nil, Confirmed: confirm, QA: blockers, Shown: shown}))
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
func (h *Handler) closeDirect(ctx context.Context, id, why string, confirm bool, shown []taskmodel.QABlocker) (*taskmodel.Task, error) {
	done := taskmodel.StatusDone
	t, err := h.svc.Update(ctx, id, &task.UpdateInput{
		Status: &done, Reason: &why, CloseDirect: true, CloseWithOpenSubtasks: confirm, QAConfirm: shown,
	})
	if err != nil {
		return nil, err
	}
	if h.comments != nil {
		body := "Closed directly by the owner, review skipped.\n\n" + strings.TrimSpace(why)
		if _, cerr := h.comments.Create(ctx, id, body); cerr != nil {
			logctx.L(ctx, h.log).Error("comment on direct close", zap.String("task", t.Key), zap.Error(cerr))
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
	return !wf.IsValidTransition(cur.WorkStatus(), taskmodel.StatusDone), nil
}
