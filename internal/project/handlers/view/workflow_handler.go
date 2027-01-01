package view

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/project/views"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// validStatusName matches lowercase letters, digits, and underscores.
// Must start with a letter. Prevents special characters that could
// cause display issues or transition key ambiguity.
var validStatusName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// RegisterWorkflowRoutes registers workflow settings endpoints on the project group.
// The add/remove/reset endpoints return a re-rendered form partial for HTMX swap,
// eliminating the need for client-side JavaScript to manipulate the DOM.
func (h *Handler) RegisterWorkflowRoutes(r fiber.Router) {
	r.Get("/projects/:id/settings/workflow", h.workflowSettings)
	r.Put("/projects/:id/settings/workflow", h.saveWorkflow)
	r.Post("/projects/:id/settings/workflow/add-status", h.addWorkflowStatus)
	r.Post("/projects/:id/settings/workflow/remove-status", h.removeWorkflowStatus)
	r.Post("/projects/:id/settings/workflow/reset", h.resetWorkflow)
}

// workflowSettings renders the workflow configuration page for a project.
func (h *Handler) workflowSettings(c fiber.Ctx) error {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}

	wf := p.Settings.StatusWorkflow
	if wf == nil {
		wf = taskmodel.DefaultWorkflow()
	}

	return renderTempl(c, views.WorkflowSettingsPage(p.Name, views.WorkflowView{ProjectID: p.ID.Hex(), Workflow: wf}))
}

// saveWorkflow validates and persists a new workflow for the project.
// The form comes back either way: saved, or with the reason why not.
func (h *Handler) saveWorkflow(c fiber.Ctx) error {
	projectID := c.Params("id")
	wf := parseWorkflowForm(c)

	if err := h.svc.UpdateWorkflow(c.Context(), projectID, wf); err != nil {
		var refused *errx.Error
		if !errors.As(err, &refused) || refused.Kind() != errx.KindValidation {
			return err
		}
		return renderTempl(c, views.WorkflowForm(views.WorkflowView{ProjectID: projectID, Workflow: wf, Error: refused.Error(), State: views.WorkflowUnsaved}))
	}
	return renderTempl(c, views.WorkflowForm(views.WorkflowView{ProjectID: projectID, Workflow: wf, State: views.WorkflowSaved}))
}

// addWorkflowStatus adds a new status to the in-progress workflow form and re-renders.
func (h *Handler) addWorkflowStatus(c fiber.Ctx) error {
	projectID := c.Params("id")
	wf := parseWorkflowForm(c)

	typed := c.FormValue("new_status")
	newStatus := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(typed)), " ", "_")

	v := views.WorkflowView{ProjectID: projectID, Workflow: wf, State: views.WorkflowUnsaved}
	switch {
	case newStatus == "":
		v.Error = "Type the name of the new status"
	case !validStatusName.MatchString(newStatus):
		v.Error = "Status name must start with a letter and contain only lowercase letters, digits, and underscores"
	case wf.HasStatus(newStatus):
		v.Error = "The workflow already has this status"
	default:
		wf.Statuses = append(wf.Statuses, newStatus)
	}
	if v.Error != "" {
		v.Typed = typed
	}
	return renderTempl(c, views.WorkflowForm(v))
}

// removeWorkflowStatus removes a status from the in-progress workflow form,
// cleans up transitions referencing it, and re-renders.
func (h *Handler) removeWorkflowStatus(c fiber.Ctx) error {
	projectID := c.Params("id")
	wf := parseWorkflowForm(c)

	target := c.FormValue("remove_status")
	filtered := make([]string, 0, len(wf.Statuses))
	for _, s := range wf.Statuses {
		if s != target {
			filtered = append(filtered, s)
		}
	}
	wf.Statuses = filtered

	// Remove transitions involving the removed status.
	delete(wf.Transitions, target)
	for from, tos := range wf.Transitions {
		clean := make([]string, 0, len(tos))
		for _, to := range tos {
			if to != target {
				clean = append(clean, to)
			}
		}
		wf.Transitions[from] = clean
	}

	return renderTempl(c, views.WorkflowForm(views.WorkflowView{ProjectID: projectID, Workflow: wf, State: views.WorkflowUnsaved}))
}

// resetWorkflow resets the workflow form to the default 4-status workflow.
func (h *Handler) resetWorkflow(c fiber.Ctx) error {
	projectID := c.Params("id")
	return renderTempl(c, views.WorkflowForm(views.WorkflowView{ProjectID: projectID, Workflow: taskmodel.DefaultWorkflow(), State: views.WorkflowUnsaved}))
}

// parseWorkflowForm reconstructs a StatusWorkflow from form data.
// Statuses are stored as indexed hidden inputs (status-0, status-1, ..., status-count).
// Transitions are stored as checkboxes named "t-{fromIdx}-{toIdx}" with value "1".
// Index-based keys avoid ambiguity when status names contain hyphens.
func parseWorkflowForm(c fiber.Ctx) *taskmodel.StatusWorkflow {
	count, _ := strconv.Atoi(c.FormValue("status-count"))
	statuses := make([]string, 0, count)
	for i := range count {
		s := c.FormValue(fmt.Sprintf("status-%d", i))
		if s != "" {
			statuses = append(statuses, s)
		}
	}

	transitions := make(map[string][]string)
	for fi, from := range statuses {
		for ti, to := range statuses {
			if fi == ti {
				continue
			}
			key := fmt.Sprintf("t-%d-%d", fi, ti)
			if c.FormValue(key) != "" {
				transitions[from] = append(transitions[from], to)
			}
		}
	}

	return &taskmodel.StatusWorkflow{
		Statuses:    statuses,
		Transitions: transitions,
	}
}
