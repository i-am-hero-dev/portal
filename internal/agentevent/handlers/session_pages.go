package handlers

import (
	"context"
	"regexp"
	"slices"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
	"iamhero.dev/internal/agentmsg"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// projectKeyRe is the shape of a project key in ?project=.
var projectKeyRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,40}$`)

// page is the list. ?project= narrows it, ?s= opens one session of it.
func (h *AllSessionsHandler) page(c fiber.Ctx) error {
	project := c.Query("project")
	if project != "" && !projectKeyRe.MatchString(project) {
		return errx.Validation("invalid project key")
	}
	var b *agentevent.Board
	var weeks []runnermodel.WeekCount
	g, ctx := errgroup.WithContext(c.Context())
	g.Go(func() (err error) { b, err = h.board.Board(ctx, project); return err })
	if h.weeks != nil && project == "" {
		g.Go(func() (err error) { weeks, err = h.weeks.Weeks(ctx); return err })
	}
	if err := g.Wait(); err != nil {
		return err
	}
	v := boardView(b, project)
	v.Weeks = weeks
	v.Dispatch = h.dispatcher != nil
	if s := c.Query("s"); sessionIDRe.MatchString(s) {
		v.Open = s
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.AllSessionsPage(v).Render(c.Context(), c.Response().BodyWriter())
}

// boardView is the board of a project, "" of all.
func boardView(b *agentevent.Board, project string) views.AllSessionsView {
	v := views.AllSessionsView{Now: b.Now, Project: project, Runs: b.Runs, Rows: make([]views.AllSessionRow, len(b.Rows))}
	for i := range b.Rows {
		v.Rows[i] = views.AllSessionRow{BoardRow: b.Rows[i]}
	}
	return v
}

// detail is one opened session.
func (h *AllSessionsHandler) detail(c fiber.Ctx) error {
	sid := c.Params("sid")
	if !sessionIDRe.MatchString(sid) {
		return errx.Validation("invalid session id")
	}
	return h.renderDetail(c, sid, nil)
}

// answer is the detail after an action on the session. The list hears of it when
// the new detail is in place: before that the sent form still holds it back.
func (h *AllSessionsHandler) answer(c fiber.Ctx, sid string, add func(*views.AllSessionsView)) error {
	c.Set("HX-Trigger-After-Settle", "sessions-sent")
	return h.renderDetail(c, sid, add)
}

func (h *AllSessionsHandler) renderDetail(c fiber.Ctx, sid string, add func(*views.AllSessionsView)) error {
	var row *model.BoardRow
	var log []model.Activity
	var histories map[string][]agentmsg.Message
	g, ctx := errgroup.WithContext(c.Context())
	g.Go(func() (err error) { row, log, err = h.board.Session(ctx, sid); return err })
	g.Go(func() (err error) {
		histories, err = h.msgs.SessionHistories(ctx, []string{sid}, historyPerSession)
		return err
	})
	err := g.Wait()
	if err != nil {
		return err
	}
	d := views.DetailView{
		Row: views.AllSessionRow{BoardRow: *row}, Log: log,
		View: views.AllSessionsView{Now: utc.Now(), Folders: &views.FolderForm{}},
	}
	if d.View.Folders.Choices, err = h.choices(c.Context(), row); err != nil {
		return err
	}
	d.Row.Messages = sentMessages(histories[sid])
	if add != nil {
		add(&d.View)
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.SessionDetail(d).Render(c.Context(), c.Response().BodyWriter())
}

// hostedDetail is one opened run whose agent a runner hosts.
func (h *AllSessionsHandler) hostedDetail(c fiber.Ctx) error {
	id, err := bson.ObjectIDFromHex(c.Params("runID"))
	if err != nil {
		return errx.Validation("invalid run id")
	}
	run, log, err := h.board.HostedRun(c.Context(), id)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.HostedDetail(views.HostedView{Run: run, Log: log, Now: utc.Now()}).Render(c.Context(), c.Response().BodyWriter())
}

// choices are the projects for the "add this folder" form, read only when the
// session needs it.
func (h *AllSessionsHandler) choices(ctx context.Context, row *model.BoardRow) ([]views.ProjectChoice, error) {
	if h.projects == nil || !row.ProjectsKnown || len(row.Projects) > 0 {
		return nil, nil
	}
	list, err := h.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]views.ProjectChoice, 0, len(list))
	for _, p := range list {
		out = append(out, views.ProjectChoice{ID: p.ID.Hex(), Name: p.Key + " · " + p.Name})
	}
	return slices.Clip(out), nil
}
