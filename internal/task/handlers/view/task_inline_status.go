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
	return h.renderStatus(c, t)
}

// renderStatus shows the status as the head of the page does, hold included.
func (h *Handler) renderStatus(c fiber.Ctx, t *taskmodel.Task) error {
	item := views.FromModel(t)
	addHold(c.Context(), h.holds, h.log, t, &item)
	return renderTempl(c, views.TaskStatusDisplay(item))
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
	allowedStatuses := wf.Transitions[t.WorkStatus()]
	switch t.Status {
	case taskmodel.StatusCancelled, taskmodel.StatusSomeday, taskmodel.StatusDone:
		// A person may take a closed or parked task back to any open status in
		// one step. Done is not among them: from cancelled and someday it is a
		// direct close, which the editor offers as "Done…" with its explanation.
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
		FromPage:              true,
		QAConfirm:             shownFindings(c),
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
		t, err = h.closeDirect(c.Context(), c.Params("id"), reason, input.CloseWithOpenSubtasks, input.QAConfirm)
	} else {
		t, err = h.svc.Update(c.Context(), c.Params("id"), input)
	}
	var open *task.OpenSubtasksError
	if errors.As(err, &open) {
		// Ask first (HERO-131): same form, the open subtasks named, and a
		// "Close anyway" that resends the choice with confirm=1.
		return renderTempl(c, views.TaskStatusConfirm(views.FromModel(cur), views.StatusConfirm{
			Status: status, Reason: reason, Msg: open.Error(), Yes: "Close anyway", No: "Keep open",
			Confirmed: true, QA: input.QAConfirm, Shown: input.QAConfirm}))
	}
	if msg, blockers, ok := qaRefusal(err, input.QAConfirm); ok {
		return h.renderQAConfirm(c, views.StatusConfirm{Status: status, Reason: reason, Msg: msg, No: "Keep open",
			Confirmed: input.CloseWithOpenSubtasks, QA: blockers, Shown: input.QAConfirm})
	}
	var unrep *task.UnreportedScenariosError
	if errors.As(err, &unrep) {
		// Soft stop (HERO-142): the same confirm, worded for a hand-over.
		return renderTempl(c, views.TaskStatusConfirm(views.FromModel(cur), views.StatusConfirm{
			Status: status, Reason: reason, Msg: unrep.Error() + " — hand over anyway?", Yes: "Hand over anyway", No: "Not yet", Confirmed: true}))
	}
	if err != nil {
		return err
	}
	// Status moves counts in the sidebar and lines in the activity log.
	c.Set("HX-Trigger", "gtd-changed")
	return h.renderStatus(c, t)
}

// reopenTargets are the statuses a closed or parked task can go back to: every
// workflow status except done, in workflow order.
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
