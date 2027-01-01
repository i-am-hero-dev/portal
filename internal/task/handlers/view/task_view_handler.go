// Package view provides task Templ page rendering handlers.
package view

import (
	"fmt"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
)

// Handler renders task Templ pages.
type Handler struct {
	svc        task.Service
	projectSvc project.Service
	log        *zap.Logger
	files      FileAdder                 // optional: attachments sent with the create form
	comments   task.CommentService       // optional: the explanation of a direct close
	liveness   agentevent.LivenessReader // optional: "agent working now" on subtask rows
	people     task.People               // optional: names the assignee in the head
	keys       task.KeyFinder            // optional: /t/KEY looks in all of the person's tenants
	tiers      TierViews                 // optional: tier chip on subtask rows
	holds      task.Holds                // optional: what a task waits for
	names      task.Names                // optional: names of the other people of a shared space
}

// New creates a new task view handler.
func New(svc task.Service, projectSvc project.Service, log *zap.Logger) *Handler {
	return &Handler{svc: svc, projectSvc: projectSvc, log: log}
}

// RegisterRoutes registers task view routes on a protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks", h.list)
	r.Get("/tasks/new", h.createForm)
	r.Post("/tasks", h.create)
	r.Get("/tasks/:id", h.detail)
	r.Get("/tasks/:id/edit", h.editForm)
	r.Put("/tasks/:id", h.update)
	r.Delete("/tasks/:id", h.delete)
	r.Get("/tasks/:id/subtasks", h.listSubtasks)
	r.Post("/tasks/:id/subtasks", h.createSubtask)
	r.Put("/tasks/:id/reorder", h.reorderSubtask)
	r.Get("/tasks/:id/tab/history", h.tabHistory)

	// Inline edit endpoints (title, description, type, priority, status).
	h.RegisterInlineRoutes(r)
}

func renderTempl(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}

func (h *Handler) list(c fiber.Ctx) error {
	// The project task list is the GTD "all open tasks" view narrowed to the
	// project, so it renders with the same rows as /next. The ID is parsed
	// first so only a real hex ID goes into the redirect.
	if c.Query("projectID") == "" {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/all")
	}
	oid, err := bson.ObjectIDFromHex(c.Query("projectID"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "projectID must be a valid project id")
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/all?project=" + oid.Hex())
}

func (h *Handler) createForm(c fiber.Ctx) error {
	// projectID ends up in Back/Cancel links: only a real hex ID passes;
	// empty is allowed (the form then asks for a project).
	projectID := c.Query("projectID")
	if projectID != "" {
		oid, err := bson.ObjectIDFromHex(projectID)
		if err != nil {
			return errx.Validation("projectID must be a valid project id")
		}
		projectID = oid.Hex()
	}
	return renderTempl(c, views.TaskCreatePage(projectID, h.files != nil && h.files.SupportsDirectUploads()))
}

func (h *Handler) create(c fiber.Ctx) error {
	projectID := c.FormValue("projectID")
	if projectID == "" {
		return errx.Validation("projectID is required")
	}

	files, err := h.readCreateFiles(c)
	if err != nil {
		return err
	}
	input := &task.CreateInput{
		ProjectID:   projectID,
		Title:       c.FormValue("title"),
		Description: c.FormValue("description"),
		Type:        c.FormValue("type"),
		Priority:    c.FormValue("priority"),
		AssigneeID:  c.FormValue("assigneeID"),
		DeferUntil:  c.FormValue("deferUntil"),
		DeferReason: c.FormValue("deferReason"),
		DueAt:       c.FormValue("dueAt"),
		Flagged:     c.FormValue("flagged") == "on",
	}

	t, err := h.svc.Create(c.Context(), input)
	if err != nil {
		return err
	}
	h.attachCreated(c.Context(), t.ID, files)

	c.Set("HX-Redirect", fmt.Sprintf("/tasks/%s", t.ID.Hex()))
	return c.SendStatus(fiber.StatusCreated)
}

func (h *Handler) detail(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	ancestors, err := h.ancestors(c, t)
	if err != nil {
		return err
	}
	// Tasks above the nesting limit can hold subtasks (action groups).
	canNest := len(ancestors)+1 < task.MaxTaskDepth
	var subtasks []*taskmodel.Task
	if canNest {
		if subtasks, err = h.subtaskRows(c.Context(), t.ID.Hex()); err != nil {
			return err
		}
	}
	item := views.FromModel(t)
	item.AssigneeName = assigneeName(c.Context(), h.people, h.log, item.AssigneeID)
	addHold(c.Context(), h.holds, h.log, t, &item)
	if n := len(ancestors); n > 0 {
		item.ParentKey, item.ParentTitle = ancestors[n-1].Key, ancestors[n-1].Title
	}
	return renderTempl(c, views.TaskDetailPage(item, ancestors, h.subtaskItems(c.Context(), subtasks), canNest))
}

func (h *Handler) editForm(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskEditPage(views.FromModel(t)))
}

func (h *Handler) delete(c fiber.Ctx) error {
	id := c.Params("id")

	// Fetch task before deleting to get projectID for redirect.
	t, err := h.svc.GetByID(c.Context(), id)
	if err != nil {
		return err
	}

	if err := h.svc.Delete(c.Context(), id); err != nil {
		return err
	}

	c.Set("HX-Redirect", fmt.Sprintf("/tasks?projectID=%s", t.ProjectID.Hex()))
	return c.SendStatus(fiber.StatusOK)
}

// ancestors returns the breadcrumb of t, root first. The walk is bounded
// by the nesting limit so bad data cannot loop.
func (h *Handler) ancestors(c fiber.Ctx, t *taskmodel.Task) ([]views.Crumb, error) {
	var out []views.Crumb
	for cur := t; cur.ParentTaskID != nil && len(out) < task.MaxTaskDepth; {
		parent, err := h.svc.GetByID(c.Context(), cur.ParentTaskID.Hex())
		if err != nil {
			return nil, err
		}
		out = append([]views.Crumb{{ID: parent.ID.Hex(), Key: parent.Key, Title: parent.Title}}, out...)
		cur = parent
	}
	return out, nil
}
