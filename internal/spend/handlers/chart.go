package handlers

import (
	"context"
	"fmt"
	"strconv"
	"time"
	_ "time/tzdata" // the images have no time zone files

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/spend/views"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// zoneHeader is the browser's time zone, sent by static/js/handlers.js.
const zoneHeader = "X-Timezone"

// TasksByID names the tasks of a bar, those the caller may see.
type TasksByID interface {
	ByIDs(ctx context.Context, ids []bson.ObjectID) ([]*taskmodel.Task, error)
}

// ChartHandler serves the spend chart of the project page. It reads only the
// stored hours, never sessions or runs.
type ChartHandler struct {
	projects Projects
	hours    spend.HourReader
	tasks    TasksByID
	now      func() time.Time
}

// NewChart builds the handler.
func NewChart(projects Projects, hours spend.HourReader, tasks TasksByID) *ChartHandler {
	return &ChartHandler{projects: projects, hours: hours, tasks: tasks, now: utc.Now}
}

// WithNow sets the clock (tests).
func (h *ChartHandler) WithNow(now func() time.Time) *ChartHandler {
	h.now = now
	return h
}

// RegisterRoutes adds the fragment to the session-protected group.
func (h *ChartHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/spend-chart", h.chart)
}

func (h *ChartHandler) chart(c fiber.Ctx) error {
	p, err := h.projects.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	ch, err := h.layout(c)
	if err != nil {
		return err
	}
	parts, err := h.hours.Bars(c.Context(), p.ID, ch.From(), ch.To(), ch.Unit(), ch.From().Location())
	if err != nil {
		return errx.Internal("the stored hours could not be read; try again").Wrap(err)
	}
	ch.Fill(parts)
	at, err := strconv.ParseInt(c.Query("at", "0"), 10, 64)
	if err != nil {
		return errx.Validation("at must be the start of a bar in unix seconds")
	}
	chosen := ch.Choose(at)
	tasks, err := h.named(c.Context(), ch.Bars[chosen].Tasks)
	if err != nil {
		return err
	}
	picked := at != 0 && ch.Bars[chosen].At.Unix() == at
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.Chart(views.NewChartView(p.ID.Hex(), ch, chosen, picked, tasks)).Render(c.Context(), c)
}

// layout reads which view is asked for. An unknown time zone reads as UTC.
func (h *ChartHandler) layout(c fiber.Ctx) (*model.Chart, error) {
	loc, err := time.LoadLocation(c.Get(zoneHeader))
	if err != nil || loc == time.Local {
		loc = time.UTC
	}
	now := h.now().In(loc)
	view := c.Query("view", model.ViewDays)
	switch view {
	case model.ViewDays, model.ViewHours:
		return model.NewChart(view, now, now), nil
	case model.ViewDay:
		day, err := time.Parse(time.DateOnly, c.Query("day")) // a date, not a moment: midnight can be missing in loc
		if err != nil || !model.ShownDay(day, now) {
			return nil, errx.Validation("day must be one of the last 30 days, like 2026-12-21")
		}
		return model.NewChart(view, day, now), nil
	}
	return nil, errx.Validation("view must be days, day or 48h")
}

// named puts keys and titles to the tasks of a bar. One the caller cannot
// see keeps its price, so the list adds up, and has no name.
func (h *ChartHandler) named(ctx context.Context, parts []model.TaskBar) ([]views.ChartTask, error) {
	ids := make([]bson.ObjectID, len(parts))
	for i := range parts {
		ids[i] = parts[i].TaskID
	}
	found, err := h.tasks.ByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("tasks of the spend chart: %w", err)
	}
	byID := make(map[bson.ObjectID]*taskmodel.Task, len(found))
	for _, t := range found {
		byID[t.ID] = t
	}
	out := make([]views.ChartTask, len(parts))
	for i, p := range parts {
		out[i] = views.ChartTask{USD: p.USD, Tokens: p.UnpricedTokens}
		if t := byID[p.TaskID]; t != nil {
			out[i].Key, out[i].Title = t.Key, t.Title
		}
	}
	return out, nil
}
