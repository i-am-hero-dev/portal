// Package handlers exposes the deploy marker (HERO-100): a deploy script
// tells iamhero which commits went live, and tasks holding them are marked
// deployed to that environment.
package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/errx"
)

// Deployer records a release.
type Deployer interface {
	Deploy(ctx context.Context, in delivery.Deploy) (*delivery.DeployResult, error)
}

// Handler serves POST /api/v1/deploys.
type Handler struct{ svc Deployer }

// New creates the handler.
func New(svc Deployer) *Handler { return &Handler{svc: svc} }

// RegisterRoutes registers on the protected group (Bearer api token).
func (h *Handler) RegisterRoutes(r fiber.Router) { r.Post("/api/v1/deploys", h.deploy) }

// DeployRequest is the body the deploy script sends.
type DeployRequest struct {
	Env     string   `json:"env"`
	SHA     string   `json:"sha"`
	Commits []string `json:"commits"`
}

func (h *Handler) deploy(c fiber.Ctx) error {
	var req DeployRequest
	if err := c.Bind().JSON(&req); err != nil {
		return errx.Validation("body must be JSON: {env, sha, commits}")
	}
	res, err := h.svc.Deploy(c.Context(), delivery.Deploy{Env: req.Env, SHA: req.SHA, Commits: req.Commits})
	if err != nil {
		return err
	}
	return c.JSON(res)
}
