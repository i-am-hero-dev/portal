// Package handlers serves the pace card of the project page.
package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/pace/model"
	"iamhero.dev/internal/pace/views"
	projectmodel "iamhero.dev/internal/project/model"
)

// Projects finds the project of the card, with its limits.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// Counts reads the newest stored count of a project (pace service), nil for none yet.
type Counts interface {
	Newest(ctx context.Context, projectID bson.ObjectID) (*model.Row, error)
}

// Block serves the card. It reads only the stored row: the count itself runs in
// the background, so the page stays within its time budget.
type Block struct {
	projects Projects
	counts   Counts
}

// NewBlock creates the handler.
func NewBlock(projects Projects, counts Counts) *Block {
	return &Block{projects: projects, counts: counts}
}

// RegisterRoutes registers the card on the protected group.
func (h *Block) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/pace", h.card)
}

func (h *Block) card(c fiber.Ctx) error {
	p, err := h.projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	row, err := h.counts.Newest(c.Context(), p.ID)
	if err != nil {
		return err
	}
	repairs, back := p.Settings.PaceLimits()
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.PaceBlock(views.NewBlock(p.ID.Hex(), row, repairs, back)).Render(c.Context(), c)
}
