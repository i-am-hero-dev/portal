// Package view serves the WAL page of a project: a read-only feed with a
// filter. Entries are written through the MCP tools only.
package view

import (
	"context"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/views"
	"iamhero.dev/pkg/errx"
)

// pageSize is how many entries one page shows.
const pageSize = 30

// Projects finds the project a page is about; one outside the caller's
// areas is NotFound.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// Repos lists the git remotes of a project; optional, only used to link
// commit codes.
type Repos interface {
	ListRoutes(ctx context.Context, projectID string) (*agentevent.RouteList, error)
}

// Handler renders the WAL page.
type Handler struct {
	wal      wal.Service
	projects Projects
	repos    Repos
	log      *zap.Logger
}

// New creates the handler; repos may be nil (commit codes are then not links).
func New(w wal.Service, projects Projects, repos Repos, log *zap.Logger) *Handler {
	return &Handler{wal: w, projects: projects, repos: repos, log: log}
}

// RegisterRoutes registers the page and its live part on a protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/wal", h.page(views.Page))
	r.Get("/projects/:id/wal/feed", h.page(views.Feed))
}

func (h *Handler) page(comp func(views.PageData) templ.Component) fiber.Handler {
	return func(c fiber.Ctx) error {
		p, err := h.projects.GetByID(c.Context(), c.Params("id"))
		if err != nil {
			return err
		}
		d := views.PageData{
			ProjectID: p.ID.Hex(), ProjectKey: p.Key, ProjectName: p.Name, Before: strings.TrimSpace(c.Query("before")),
			Filter: views.Filter{
				Kind: strings.ToUpper(strings.TrimSpace(c.Query("kind"))), Task: strings.ToUpper(strings.TrimSpace(c.Query("task"))),
				Query: strings.TrimSpace(c.Query("q")),
			},
		}
		entries, err := h.wal.Read(c.Context(), &wal.ReadInput{
			ProjectKey: p.Key, Kind: d.Filter.Kind, TaskKey: d.Filter.Task, Query: d.Filter.Query,
			Before: d.Before, Limit: pageSize + 1,
		})
		if err != nil {
			// A filter the person typed wrong is shown on the page; anything
			// else (a missing project, a store failure) is the error handler's.
			if errx.HTTPStatus(err) != fiber.StatusUnprocessableEntity {
				return err
			}
			d.Problem = err.Error()
			entries = nil
		}
		if len(entries) > pageSize {
			entries = entries[:pageSize]
			d.Older = entries[pageSize-1].ID.Hex()
		}
		d.Entries = views.NewEntries(entries, h.commitBase(c.Context(), p.ID.Hex()))
		c.Set("Content-Type", "text/html; charset=utf-8")
		return comp(d).Render(c.Context(), c)
	}
}
