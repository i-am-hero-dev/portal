// Package view — assignee_handler.go serves the assignee field of the task
// page: who is responsible for the task.
package view

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
)

// AssigneeHandler is the inline editor of a task's assignee.
type AssigneeHandler struct {
	tasks  task.Service
	people task.People
	log    *zap.Logger
}

// NewAssigneeHandler creates the handler. people may be nil (no member
// directory wired): the picker then offers only "unassigned".
func NewAssigneeHandler(tasks task.Service, people task.People, log *zap.Logger) *AssigneeHandler {
	return &AssigneeHandler{tasks: tasks, people: people, log: log}
}

// RegisterRoutes registers the routes on a protected group.
func (h *AssigneeHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/assignee", h.display)
	r.Get("/tasks/:id/assignee/edit", h.edit)
	r.Put("/tasks/:id/assignee", h.save)
}

func (h *AssigneeHandler) display(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	item := views.FromModel(t)
	item.AssigneeName = assigneeName(c.Context(), h.people, h.log, item.AssigneeID)
	return renderTempl(c, views.TaskAssigneeDisplay(item))
}

func (h *AssigneeHandler) edit(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	options, err := personOptions(c.Context(), h.people)
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskAssigneeEdit(views.FromModel(t), options))
}

// save stores the picked member. The service checks that the person
// belongs to the workspace; a refusal shows above the field like any other
// failed inline edit.
func (h *AssigneeHandler) save(c fiber.Ctx) error {
	assignee := c.FormValue("assignee")
	t, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{AssigneeID: &assignee})
	if err != nil {
		return err
	}
	c.Set("HX-Trigger", "gtd-changed") // lists and the Next count change with it
	item := views.FromModel(t)
	item.AssigneeName = assigneeName(c.Context(), h.people, h.log, item.AssigneeID)
	return renderTempl(c, views.TaskAssigneeDisplay(item))
}

// personOptions lists the picker entries; nil people gives none.
func personOptions(ctx context.Context, people task.People) ([]views.PersonOption, error) {
	if people == nil {
		return nil, nil
	}
	list, err := people.Members(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]views.PersonOption, 0, len(list))
	for _, p := range list {
		out = append(out, views.PersonOption{ID: p.ID, Name: p.Name})
	}
	return out, nil
}

// assigneeName is the display name of the assignee with this id. "" is
// unassigned and has no name. A person the directory cannot name (a member
// who left, no directory, a failed lookup) shows as "member": the task page
// must not fail because of a label.
func assigneeName(ctx context.Context, people task.People, log *zap.Logger, id string) string {
	if id == "" {
		return ""
	}
	if people == nil {
		return "member"
	}
	list, err := people.Members(ctx)
	if err != nil {
		logctx.L(ctx, log).Debug("assignee name: members not readable", zap.String("assigneeID", id), zap.Error(err))
		return "member"
	}
	for _, p := range list {
		if p.ID == id {
			return p.Name
		}
	}
	return "member"
}
