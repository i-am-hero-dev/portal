package handlers

import (
	"context"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/spend/views"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Projects loads a project with tenant and area scope; one the caller cannot
// see is not found.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// DoneTasks lists a project's tasks finished in [from, to).
type DoneTasks interface {
	DoneInProject(ctx context.Context, projectID bson.ObjectID, from, to time.Time) ([]*taskmodel.Task, error)
}

// ProjectHandler serves the "spend per task" card of the project page. The
// card and each of its weeks are separate requests, so the page shows the weeks
// at once and a week that can not be read does not take the others with it.
type ProjectHandler struct {
	projects Projects
	tasks    DoneTasks
	spend    spend.TotalReader
	now      func() time.Time
}

// NewProject builds the handler.
func NewProject(projects Projects, tasks DoneTasks, r spend.TotalReader) *ProjectHandler {
	return &ProjectHandler{projects: projects, tasks: tasks, spend: r, now: utc.Now}
}

// WithNow sets the clock (tests).
func (h *ProjectHandler) WithNow(now func() time.Time) *ProjectHandler {
	h.now = now
	return h
}

// RegisterRoutes adds the fragments to the session-protected group.
func (h *ProjectHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/spend", h.card)
	r.Get("/projects/:id/spend/:week", h.week)
}

// card lists the weeks with how many tasks were done; the prices come with
// each week's own request.
func (h *ProjectHandler) card(c fiber.Ctx) error {
	p, err := h.projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	now := h.now()
	done, err := h.done(c.Context(), p.ID, model.FirstWeek(now), now)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.Project(views.NewProjectView(p.ID.Hex(), done, now)).Render(c.Context(), c)
}

// week renders one week with its prices.
func (h *ProjectHandler) week(c fiber.Ctx) error {
	p, err := h.projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	now := h.now()
	start, err := time.Parse(time.DateOnly, c.Params("week"))
	if err != nil || !model.ShownWeek(start, now) {
		return errx.Validation("week must be the Monday of one of the last 8 weeks, like 2026-12-21")
	}
	tasks, err := h.done(c.Context(), p.ID, start, start.AddDate(0, 0, 7))
	if err != nil {
		return err
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i := range tasks {
		ids[i] = tasks[i].ID
	}
	totals, err := h.spend.Totals(c.Context(), ids)
	if err != nil {
		return fmt.Errorf("spend of the week: %w", err)
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.WeekRows(&views.WeekView{ProjectID: p.ID.Hex(), Now: now, Week: model.SumWeek(start, tasks, totals)}).Render(c.Context(), c)
}

func (h *ProjectHandler) done(ctx context.Context, projectID bson.ObjectID, from, to time.Time) ([]model.DoneTask, error) {
	tasks, err := h.tasks.DoneInProject(ctx, projectID, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]model.DoneTask, 0, len(tasks))
	for _, t := range tasks {
		if t.CompletedAt != nil {
			out = append(out, model.DoneTask{ID: t.ID, Key: t.Key, Title: t.Title, DoneAt: *t.CompletedAt})
		}
	}
	return out, nil
}
