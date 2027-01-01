// Package gtd — api.go exposes views, perspectives and the review queue as JSON.
package gtd

import (
	"github.com/gofiber/fiber/v3"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// APIHandler serves /api/v1/views, /api/v1/perspectives and /api/v1/review.
type APIHandler struct{ svc *Service }

// NewAPIHandler creates the handler.
func NewAPIHandler(svc *Service) *APIHandler { return &APIHandler{svc: svc} }

// RegisterRoutes registers the JSON API on the protected group.
func (h *APIHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/v1/views/counts", h.counts)
	r.Get("/api/v1/views/:view", h.view)
	r.Get("/api/v1/perspectives", h.listPerspectives)
	r.Post("/api/v1/perspectives", h.createPerspective)
	r.Delete("/api/v1/perspectives/:id", h.deletePerspective)
	r.Get("/api/v1/review", h.review)
	r.Post("/api/v1/tags/hold", h.setTagHold)
}

// TagHoldRequest is the body of POST /api/v1/tags/hold. The key goes in
// the body, not the path, because nested keys contain "/".
type TagHoldRequest struct {
	Key  string `json:"key"`
	Hold bool   `json:"hold"`
}

// setTagHold puts a tag on hold or resumes it; answers 204.
func (h *APIHandler) setTagHold(c fiber.Ctx) error {
	var req TagHoldRequest
	if err := c.Bind().JSON(&req); err != nil {
		return errx.Validation("invalid JSON body")
	}
	if err := h.svc.SetTagHold(c.Context(), req.Key, req.Hold); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// ViewResponse is the result of one view.
type ViewResponse struct {
	Data []*taskmodel.Task `json:"data"`
}

// CountsResponse holds badge counts and per-tag available counts.
type CountsResponse struct {
	Views map[string]int `json:"views"`
	Tags  []TagCount     `json:"tags"`
}

// PerspectiveRequest is the body of POST /api/v1/perspectives.
type PerspectiveRequest struct {
	Name   string `json:"name"`
	Filter Filter `json:"filter"`
}

// PerspectiveResponse wraps one perspective.
type PerspectiveResponse struct {
	Data *Perspective `json:"data"`
}

// PerspectiveListResponse wraps the user's perspectives.
type PerspectiveListResponse struct {
	Data []*Perspective `json:"data"`
}

// ReviewResponse lists projects due for review.
type ReviewResponse struct {
	Data []*projectmodel.Project `json:"data"`
}

// FilterFromQuery reads narrowing parameters shared by API and pages.
func FilterFromQuery(c fiber.Ctx, view string) Filter {
	return Filter{
		View: view, Tag: c.Query("tag"), ProjectID: c.Query("project"),
		Status: c.Query("status"), Search: c.Query("q"), DueWithinDays: fiber.Query[int](c, "days"),
		Unclaimed: c.Query("unclaimed") == "true", Mine: c.Query("mine") == "true",
	}
}

func (h *APIHandler) view(c fiber.Ctx) error {
	_, tasks, err := h.svc.View(c.Context(), FilterFromQuery(c, c.Params("view")))
	if err != nil {
		return err
	}
	return c.JSON(ViewResponse{Data: tasks})
}

func (h *APIHandler) counts(c fiber.Ctx) error {
	snap, err := h.svc.Snapshot(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(CountsResponse{Views: snap.Index.Counts(), Tags: snap.Index.SortedTags()})
}

func (h *APIHandler) listPerspectives(c fiber.Ctx) error {
	list, err := h.svc.Perspectives(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(PerspectiveListResponse{Data: list})
}

func (h *APIHandler) createPerspective(c fiber.Ctx) error {
	var req PerspectiveRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	p, err := h.svc.SavePerspective(c.Context(), req.Name, req.Filter)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(PerspectiveResponse{Data: p})
}

func (h *APIHandler) deletePerspective(c fiber.Ctx) error {
	if err := h.svc.DeletePerspective(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *APIHandler) review(c fiber.Ctx) error {
	list, err := h.svc.ReviewQueue(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(ReviewResponse{Data: list})
}
