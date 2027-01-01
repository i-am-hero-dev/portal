// Package handlers serves the release card of the project page.
package handlers

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/views"
	"iamhero.dev/pkg/errx"
)

// Releases is what the card needs of the release service.
type Releases interface {
	Candidate(ctx context.Context, projectID bson.ObjectID) (*release.State, error)
	Hold(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*model.Mark, error)
	Clear(ctx context.Context, projectID bson.ObjectID, markID string) (*model.Mark, error)
	Approve(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*model.Mark, error)
	SetChecksFrom(ctx context.Context, projectID bson.ObjectID, names []string, from string) ([]string, error)
}

// Projects loads a project of the person; one they cannot see is not found.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// Card serves the card.
type Card struct {
	releases Releases
	projects Projects
}

// NewCard creates the handler.
func NewCard(releases Releases, projects Projects) *Card {
	return &Card{releases: releases, projects: projects}
}

// RegisterRoutes mounts the card on the session group: an API token cannot
// reach these paths, so an agent can neither clear a hold nor approve here.
func (h *Card) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/release", h.on(nil))
	r.Post("/projects/:id/release/marks", h.on(h.mark))
	r.Post("/projects/:id/release/marks/:mark/clear", h.on(h.clearMark))
	r.Post("/projects/:id/release/checks", h.on(h.checks))
}

// on loads the project, does the change, if any, and answers with the card and
// what the change did.
func (h *Card) on(change func(c fiber.Ctx, projectID bson.ObjectID) (said string, err error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		if _, err := bson.ObjectIDFromHex(c.Params("id")); err != nil {
			return errx.NotFound("project not found")
		}
		p, err := h.projects.GetByID(c.Context(), c.Params("id"))
		if err != nil {
			return err
		}
		said := ""
		if change != nil {
			if said, err = change(c, p.ID); err != nil {
				return err
			}
		}
		st, err := h.releases.Candidate(c.Context(), p.ID)
		if err != nil {
			return err
		}
		c.Set("Content-Type", "text/html; charset=utf-8")
		return views.Card(&views.CardView{ProjectID: p.ID.Hex(), Said: said, State: st}).Render(c.Context(), c)
	}
}

func (h *Card) mark(c fiber.Ctx, projectID bson.ObjectID) (string, error) {
	do, said := h.releases.Hold, "The commit is on hold."
	switch c.FormValue("kind") {
	case model.KindHold:
	case model.KindApproval:
		do, said = h.releases.Approve, "The commit is approved."
	default:
		return "", errx.Validation("choose Hold or Approve")
	}
	_, err := do(c.Context(), projectID, c.FormValue("sha"), c.FormValue("reason"))
	return said, err
}

func (h *Card) clearMark(c fiber.Ctx, projectID bson.ObjectID) (string, error) {
	return clearSaid(h.releases.Clear(c.Context(), projectID, c.Params("mark")))
}

func clearSaid(m *model.Mark, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if m.Kind == model.KindApproval {
		return "The approval is withdrawn.", nil
	}
	return "The hold is cleared.", nil
}

func (h *Card) checks(c fiber.Ctx, projectID bson.ObjectID) (string, error) {
	_, err := h.releases.SetChecksFrom(c.Context(), projectID, strings.Split(c.FormValue("checks"), "\n"), c.FormValue("from"))
	return "The required checks are saved.", err
}
