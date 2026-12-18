// Package api — stale_handler.go provides HTTP endpoints for stale task
// detection: listing stale tasks, counting for dashboard badges, and
// snoozing stale tasks.
package api

import (
	"fmt"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// StaleHandler handles stale task API requests.
type StaleHandler struct {
	svc agent.StaleDetectionService
	log *zap.Logger
}

// NewStaleHandler creates a new StaleHandler.
func NewStaleHandler(svc agent.StaleDetectionService, log *zap.Logger) *StaleHandler {
	return &StaleHandler{svc: svc, log: log.Named("stale-handler")}
}

// RegisterRoutes registers stale task API routes on a protected group.
func (h *StaleHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/v1/agent/stale", h.listStale)
	r.Get("/api/v1/agent/stale/count", h.getCount)
	r.Post("/api/v1/agent/stale/:taskId/snooze", h.snooze)
}

// listStale returns stale tasks for a project from the database.
// GET /api/v1/agent/stale?projectId={id}
func (h *StaleHandler) listStale(c fiber.Ctx) error {
	projectID := c.Query("projectId")
	if projectID == "" {
		return errx.Validation("projectId query parameter is required")
	}

	tenantID := tenant.Get(c.Context())
	if tenantID == "" {
		return agent.ErrTenantIDReq
	}

	tasks, err := h.svc.ListStaleTasks(c.Context(), projectID)
	if err != nil {
		return fmt.Errorf("list stale tasks: %w", err)
	}

	items := make([]StaleTaskResponse, 0, len(tasks))
	for _, t := range tasks {
		items = append(items, StaleTaskResponse{
			TaskKey:             t.TaskKey,
			Title:               t.Title,
			Status:              t.Status,
			DaysSinceLastChange: t.DaysSinceLastChange,
			StaleAt:             t.StaleAt,
			Link:                fmt.Sprintf("/tasks/%s", t.TaskKey),
		})
	}

	return c.JSON(&StaleListResponse{Tasks: items, TotalCount: len(items)})
}

// getCount returns the stale task count for a project.
// GET /api/v1/agent/stale/count?projectId={id}
func (h *StaleHandler) getCount(c fiber.Ctx) error {
	projectID := c.Query("projectId")
	if projectID == "" {
		return errx.Validation("projectId query parameter is required")
	}

	if tenant.Get(c.Context()) == "" {
		return agent.ErrTenantIDReq
	}

	count, err := h.svc.GetStaleCount(c.Context(), projectID)
	if err != nil {
		return fmt.Errorf("get stale count: %w", err)
	}

	return c.JSON(&StaleCountResponse{Count: count})
}

// snooze clears the stale flag and resets the staleness timer.
// POST /api/v1/agent/stale/:taskId/snooze
func (h *StaleHandler) snooze(c fiber.Ctx) error {
	taskID := c.Params("taskId")
	if taskID == "" {
		return errx.Validation("taskId parameter is required")
	}

	if err := h.svc.SnoozeTask(c.Context(), taskID); err != nil {
		return fmt.Errorf("snooze task: %w", err)
	}

	return c.SendStatus(fiber.StatusOK)
}
