package view

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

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
