package api

import (
	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	agentmodel "iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/logctx"
)

// Handler handles task API requests.
type Handler struct {
	svc         task.Service
	planningSvc agent.PlanningService // optional — nil when planning not configured
	log         *zap.Logger
}

// HandlerOption configures optional Handler dependencies.
type HandlerOption func(*Handler)

// WithPlanningService sets an optional PlanningService for auto-plan on task creation.
func WithPlanningService(ps agent.PlanningService) HandlerOption {
	return func(h *Handler) { h.planningSvc = ps }
}

// New creates a new task API handler.
func New(svc task.Service, log *zap.Logger, opts ...HandlerOption) *Handler {
	h := &Handler{svc: svc, log: log}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// RegisterRoutes registers task API routes on a protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Post("/api/v1/tasks", h.create)
	r.Get("/api/v1/tasks", h.list)
	r.Get("/api/v1/tasks/key/:key", h.getByKey)
	r.Get("/api/v1/tasks/:id", h.get)
	r.Get("/api/v1/tasks/:id/subtasks", h.listSubtasks)
	r.Put("/api/v1/tasks/:id", h.update)
	r.Put("/api/v1/tasks/:id/reorder", h.reorder)
	r.Delete("/api/v1/tasks/:id", h.delete)
	r.Post("/api/v1/tasks/:id/tags", h.setTag)
	r.Post("/api/v1/tasks/:id/claim", h.claim)
	r.Delete("/api/v1/tasks/:id/claim", h.release)
	r.Get("/api/v1/tasks/:id/description-history", h.descriptionHistory)
	r.Delete("/api/v1/tasks/:id/tags/*", h.removeTag) // "*": nested keys contain "/"
}

func (h *Handler) create(c fiber.Ctx) error {
	var req CreateTaskRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	t, err := h.svc.Create(c.Context(), &task.CreateInput{
		ProjectID:    req.ProjectID,
		ParentTaskID: req.ParentTaskID,
		Title:        req.Title,
		Description:  req.Description,
		Type:         req.Type,
		Priority:     req.Priority,
		AssigneeID:   req.AssigneeID,
		DeferUntil:   req.DeferUntil,
		DeferReason:  req.DeferReason,
		DueAt:        req.DueAt,
		Flagged:      req.Flagged,
	})
	if err != nil {
		return err
	}

	resp := DataResponse{Data: toResponse(t)}

	// Auto-plan: best-effort trigger after task creation. Planning failures
	// are logged but do not affect the task creation response.
	if req.AutoPlan && h.planningSvc != nil {
		projectID, parseErr := bson.ObjectIDFromHex(req.ProjectID)
		if parseErr == nil {
			run, planErr := h.planningSvc.TriggerPlanning(c.Context(), &agentmodel.PlanningTriggerInput{
				TaskID:    t.ID,
				ProjectID: projectID,
				AutoPlan:  true,
			})
			if planErr != nil {
				logctx.L(c.Context(), h.log).Warn("auto-plan trigger failed",
					zap.Error(planErr),
					zap.String("taskID", t.ID.Hex()),
				)
			} else {
				resp.PlanningRunID = run.ID.Hex()
			}
		}
	}

	return c.Status(fiber.StatusCreated).JSON(resp)
}

func (h *Handler) list(c fiber.Ctx) error {
	projectID := c.Query("projectID")
	if projectID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "projectID query parameter is required")
	}
	tasks, err := h.svc.List(c.Context(), projectID)
	if err != nil {
		return err
	}

	resp := make([]TaskResponse, len(tasks))
	for i, t := range tasks {
		resp[i] = toResponse(t)
	}
	if err := h.addSubtaskCounts(c, resp); err != nil {
		return err
	}
	return c.JSON(ListResponse{Data: resp})
}

func (h *Handler) get(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	r := toResponse(t)
	return h.oneWithCounts(c, &r)
}

func (h *Handler) getByKey(c fiber.Ctx) error {
	t, err := h.svc.GetByKey(c.Context(), c.Params("key"))
	if err != nil {
		return err
	}
	r := toResponse(t)
	return h.oneWithCounts(c, &r)
}

// oneWithCounts answers a single task with its subtask progress.
func (h *Handler) oneWithCounts(c fiber.Ctx, r *TaskResponse) error {
	one := []TaskResponse{*r}
	if err := h.addSubtaskCounts(c, one); err != nil {
		return err
	}
	return c.JSON(DataResponse{Data: one[0]})
}

// addSubtaskCounts sets Subtasks on every response that has subtasks, in
// one count query (exact, over all subtasks, not only recent ones).
func (h *Handler) addSubtaskCounts(c fiber.Ctx, resp []TaskResponse) error {
	ids := make([]string, len(resp))
	for i := range resp {
		ids[i] = resp[i].ID
	}
	counts, err := h.svc.SubtaskCounts(c.Context(), ids)
	if err != nil {
		return err
	}
	for i := range resp {
		if sc, ok := counts[resp[i].ID]; ok {
			resp[i].Subtasks = &sc
		}
	}
	return nil
}

func (h *Handler) update(c fiber.Ctx) error {
	var req UpdateTaskRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	t, err := h.svc.Update(c.Context(), c.Params("id"), &task.UpdateInput{
		Title:       req.Title,
		Description: req.Description,
		Status:      req.Status,
		Reason:      req.Reason,
		Type:        req.Type,
		Priority:    req.Priority,
		AssigneeID:  req.AssigneeID,
		BlockedBy:   req.BlockedBy,
		DependsOn:   req.DependsOn,
		DeferUntil:  req.DeferUntil,
		DeferReason: req.DeferReason,
		DueAt:       req.DueAt,
		Flagged:     req.Flagged,
		Repeat:      req.Repeat,
		ClearRepeat: req.ClearRepeat,
	})
	if err != nil {
		return err
	}
	return c.JSON(DataResponse{Data: toResponse(t)})
}

func (h *Handler) listSubtasks(c fiber.Ctx) error {
	tasks, err := h.svc.ListSubtasks(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	resp := make([]TaskResponse, len(tasks))
	for i, t := range tasks {
		resp[i] = toResponse(t)
	}
	return c.JSON(ListResponse{Data: resp})
}

func (h *Handler) reorder(c fiber.Ctx) error {
	var req ReorderRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.svc.ReorderSubtask(c.Context(), c.Params("id"), req.Order); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) delete(c fiber.Ctx) error {
	if err := h.svc.Delete(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
