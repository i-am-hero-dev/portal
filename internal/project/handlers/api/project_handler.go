// Package api provides project JSON API handlers.
package api

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
)

// Handler handles project API requests.
type Handler struct {
	svc project.Service
	log *zap.Logger
}

// New creates a new project API handler.
func New(svc project.Service, log *zap.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// RegisterRoutes registers project API routes on a protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Post("/api/projects", h.create)
	r.Get("/api/projects", h.list)
	r.Get("/api/projects/:id", h.get)
	r.Put("/api/projects/:id", h.update)
	r.Delete("/api/projects/:id", h.delete)
	r.Post("/api/projects/:id/reviewed", h.reviewed)
}

// CreateProjectRequest is the request body for creating a project.
type CreateProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// UpdateProjectRequest is the request body for updating a project.
type UpdateProjectRequest struct {
	Name            *string `json:"name"`
	Description     *string `json:"description"`
	Type            *string `json:"type"`
	Status          *string `json:"status"`
	Area            *string `json:"area"`
	ReviewEveryDays *int    `json:"reviewEveryDays"`
}

// ProjectResponse is the JSON response for a project.
type ProjectResponse struct {
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Description       string         `json:"description"`
	Overview          string         `json:"overview,omitempty"`
	OverviewUpdatedAt *time.Time     `json:"overviewUpdatedAt,omitempty"`
	Settings          model.Settings `json:"settings"`
	Type              string         `json:"type"`
	Status            string         `json:"status"`
	Area              string         `json:"area,omitempty"`
	ReviewEveryDays   int            `json:"reviewEveryDays,omitempty"`
	LastReviewedAt    *time.Time     `json:"lastReviewedAt,omitempty"`
	CreatedAt         string         `json:"createdAt"`
	UpdatedAt         string         `json:"updatedAt"`
}

func toResponse(p *model.Project) ProjectResponse {
	return ProjectResponse{
		ID:                p.ID.Hex(),
		Name:              p.Name,
		Description:       p.Description,
		Overview:          p.Overview,
		OverviewUpdatedAt: p.OverviewUpdatedAt,
		Settings:          p.Settings,
		Type:              p.EffectiveType(),
		Status:            p.EffectiveStatus(),
		Area:              p.Area,
		ReviewEveryDays:   p.ReviewEveryDays,
		LastReviewedAt:    p.LastReviewedAt,
		CreatedAt:         p.CreatedAt.Format(time.RFC3339),
		UpdatedAt:         p.UpdatedAt.Format(time.RFC3339),
	}
}

func (h *Handler) create(c fiber.Ctx) error {
	var req CreateProjectRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	p, err := h.svc.Create(c.Context(), &project.CreateInput{
		Name:        req.Name,
		Description: req.Description,
	})
	if err != nil {
		return err
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": toResponse(p)})
}

func (h *Handler) list(c fiber.Ctx) error {
	projects, err := h.svc.List(c.Context())
	if err != nil {
		return err
	}

	resp := make([]ProjectResponse, len(projects))
	for i, p := range projects {
		resp[i] = toResponse(p)
	}
	return c.JSON(fiber.Map{"data": resp})
}

func (h *Handler) get(c fiber.Ctx) error {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"data": toResponse(p)})
}

func (h *Handler) update(c fiber.Ctx) error {
	var req UpdateProjectRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	p, err := h.svc.Update(c.Context(), c.Params("id"), &project.UpdateInput{
		Name:            req.Name,
		Description:     req.Description,
		Type:            req.Type,
		Status:          req.Status,
		Area:            req.Area,
		ReviewEveryDays: req.ReviewEveryDays,
	})
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"data": toResponse(p)})
}

func (h *Handler) delete(c fiber.Ctx) error {
	if err := h.svc.Delete(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// reviewed handles POST /api/projects/:id/reviewed (weekly review).
func (h *Handler) reviewed(c fiber.Ctx) error {
	p, err := h.svc.MarkReviewed(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"data": toResponse(p)})
}
