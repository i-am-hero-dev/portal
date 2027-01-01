package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
	project "iamhero.dev/internal/project/model"
)

// SessionNames reads the sessions of the panel with their names and state.
type SessionNames interface {
	SessionsByIDs(ctx context.Context, ids []string) ([]model.SessionRow, error)
}

// SessionHandler serves the "agent sessions" panel of the project page.
type SessionHandler struct {
	svc      agentevent.ProjectSessions
	projects agentevent.ProjectResolver
	names    SessionNames
	board    agentevent.SessionBoard
}

// NewSessions creates the handler; without names (nil) a row shows only the id,
// without a board nothing is said of the last hour.
func NewSessions(svc agentevent.ProjectSessions, projects agentevent.ProjectResolver, names SessionNames, board agentevent.SessionBoard) *SessionHandler {
	return &SessionHandler{svc: svc, projects: projects, names: names, board: board}
}

// RegisterRoutes registers the panel on the protected group.
func (h *SessionHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/agent-sessions", h.show)
}

func (h *SessionHandler) show(c fiber.Ctx) error {
	pid, err := projectID(c)
	if err != nil {
		return err
	}
	return h.render(c, pid)
}

// render reads in two steps, each at the same time: what needs only the id of the
// project, then what needs its key and the ids of its sessions.
func (h *SessionHandler) render(c fiber.Ctx, pid string) error {
	var list []model.ProjectSession
	var p *project.Project
	g, ctx := errgroup.WithContext(c.Context())
	g.Go(func() (err error) { list, err = h.svc.ListProjectSessions(ctx, pid); return err })
	g.Go(func() (err error) { p, err = h.projects.GetByID(ctx, pid); return err })
	if err := g.Wait(); err != nil {
		return err
	}
	v := views.SessionsView{ProjectID: pid, ProjectKey: p.Key, Sessions: list}
	g, ctx = errgroup.WithContext(c.Context())
	if h.names != nil && len(list) > 0 {
		g.Go(func() (err error) { v.Known, err = h.known(ctx, list); return err })
	}
	if h.board != nil {
		g.Go(func() error {
			b, err := h.board.Board(ctx, p.Key)
			if err != nil {
				return err
			}
			all := boardView(b, p.Key)
			v.Now, v.Recent = b.Now, all.LastHour()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.Sessions(v).Render(c.Context(), c.Response().BodyWriter())
}

// known are the names and the state of the sessions by id.
func (h *SessionHandler) known(ctx context.Context, list []model.ProjectSession) (map[string]views.AllSessionRow, error) {
	ids := make([]string, len(list))
	for i := range list {
		ids[i] = list[i].SessionID
	}
	rows, err := h.names.SessionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]views.AllSessionRow, len(rows))
	for i := range rows {
		out[rows[i].SessionID] = views.AllSessionRow{SessionRow: rows[i]}
	}
	return out, nil
}
