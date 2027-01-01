// Package handlers serves the security scan card of the project page and its settings.
package handlers

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/views"
	"iamhero.dev/pkg/errx"
)

// Scans is what the pages need of the service.
type Scans interface {
	Get(ctx context.Context, projectID bson.ObjectID) (*model.Scan, error)
	Card(ctx context.Context, projectID bson.ObjectID) (scan *model.Scan, found []model.Finding, total int, err error)
	SetInterval(ctx context.Context, projectID bson.ObjectID, version, days int, models bool) error
	Pass(ctx context.Context, projectID bson.ObjectID, byModel bool, repo, from, to string) error
}

// Projects loads a project of the person; one they cannot see is not found.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// Handler serves the pages.
type Handler struct {
	Scans    Scans
	Projects Projects
	// Ready: a GitHub App is set up, so repos can be read.
	Ready bool
	// CanAsk: it has a key, so a model can read them too.
	CanAsk bool
}

// RegisterRoutes mounts the pages on the session group: an API token cannot reach
// these paths.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/security-scan", h.card)
	r.Post("/projects/:id/security-scan/pass", h.pass)
	r.Get("/projects/:id/settings/security-scan", h.page)
	r.Post("/projects/:id/settings/security-scan", h.save)
}

func render(c fiber.Ctx, t templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return t.Render(c.Context(), c)
}

func (h *Handler) card(c fiber.Ctx) error {
	p, err := h.Projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return h.renderCard(c, p, "")
}

func (h *Handler) renderCard(c fiber.Ctx, p *projectmodel.Project, said string) error {
	v := &views.CardView{ProjectID: p.ID.Hex(), Ready: h.Ready, CanAsk: h.CanAsk, Said: said}
	var err error
	if v.Scan, v.Findings, v.Total, err = h.Scans.Card(c.Context(), p.ID); err != nil {
		return err
	}
	return render(c, views.Card(v))
}

func (h *Handler) pass(c fiber.Ctx) error {
	p, err := h.Projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err = h.Scans.Pass(c.Context(), p.ID, c.FormValue("by") == "model", c.FormValue("repo"), c.FormValue("from"), c.FormValue("head")); err != nil {
		return err
	}
	return h.renderCard(c, p, "The next scan goes on after these commits.")
}

func (h *Handler) view(c fiber.Ctx) (*views.SettingsView, *projectmodel.Project, error) {
	p, err := h.Projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return nil, nil, err
	}
	scan, err := h.Scans.Get(c.Context(), p.ID)
	if err != nil {
		return nil, nil, err
	}
	v := &views.SettingsView{ProjectID: p.ID.Hex(), ProjectName: p.Name, Version: scan.Version, Models: scan.Models, Ready: h.Ready, CanAsk: h.CanAsk}
	if scan.On() {
		v.Days = strconv.Itoa(scan.EveryDays)
	}
	return v, p, nil
}

func (h *Handler) page(c fiber.Ctx) error {
	v, _, err := h.view(c)
	if err != nil {
		return err
	}
	return render(c, views.SettingsPage(v))
}

// save answers with the form again: an error stands above the field, with what was
// typed and the version of the page kept.
func (h *Handler) save(c fiber.Ctx) error {
	v, p, err := h.view(c)
	if err != nil {
		return err
	}
	v.Days, v.Models = strings.TrimSpace(c.FormValue("days")), c.FormValue("models") != ""
	version, err := strconv.Atoi(c.FormValue("version"))
	if err != nil {
		return errx.Validation("Reload the page and try again.")
	}
	v.Version = version
	days := 0
	if v.Days != "" {
		if days, err = strconv.Atoi(v.Days); err != nil || days == 0 {
			days = -1 // refused below with the allowed range
		}
	}
	err = h.Scans.SetInterval(c.Context(), p.ID, version, days, v.Models)
	var xe *errx.Error
	switch {
	case err == nil:
		v.Saved, v.Version = true, version+1
	case errors.As(err, &xe) && (xe.Kind() == errx.KindValidation || xe.Kind() == errx.KindConflict):
		v.Error, v.BadDays = xe.Error(), xe.Kind() == errx.KindValidation
	default:
		return err
	}
	return render(c, views.SettingsForm(v))
}
