// Package web — forecast.go builds the 7-day planner strip shown on Today.
package web

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/pkg/utc"
)

// forecastDays is how many columns the strip has, today included.
const forecastDays = 7

// ForecastDay is one column of the planner strip.
type ForecastDay struct {
	Num, Weekday string // "25", "wed"
	Today        bool
	Weekend      bool
	Items        []ForecastItem
}

// ForecastItem is one task due that day.
type ForecastItem struct {
	ID, Title string
	// Class is the highlighter colour of the task's first context, so the
	// strip uses the same colours as the rows.
	Class            string
	Flagged, Overdue bool
	// SubDone/SubTotal are the exact subtask counts ("1/3"), as on list rows;
	// SubTotal 0 = no subtasks, nothing shown.
	SubDone, SubTotal int
}

// forecast loads open tasks due within the week and buckets them by day.
// Overdue tasks are shown in today's column (marked red): they still need
// doing today.
func (h *Handler) forecast(c fiber.Ctx) ([]ForecastDay, error) {
	snap, tasks, err := h.gtd.View(c.Context(), gtd.Filter{View: gtd.ViewDueSoon, DueWithinDays: forecastDays - 1})
	if err != nil {
		return nil, err
	}
	now := utc.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	days := make([]ForecastDay, forecastDays)
	for i := range days {
		d := start.AddDate(0, 0, i)
		wd := d.Weekday()
		days[i] = ForecastDay{
			Num: d.Format("02"), Weekday: strings.ToLower(d.Format("Mon")),
			Today: i == 0, Weekend: wd == time.Saturday || wd == time.Sunday,
		}
	}
	// Days are UTC calendar days, the same as due dates (stored as UTC
	// midnight by the date pickers). ViewDueSoon only returns tasks with a due date.
	rows := make([]TaskRow, 0, len(tasks))
	for _, t := range tasks {
		rows = append(rows, rowFor(t, snap))
	}
	h.addSubtaskCounts(c.Context(), rows)
	for k, t := range tasks {
		r := rows[k]
		i := int(t.DueAt.UTC().Sub(start).Hours() / 24)
		if i < 0 {
			i = 0 // overdue
		}
		if i >= len(days) {
			continue
		}
		it := ForecastItem{
			ID: r.ID, Title: r.Title, Flagged: r.Flagged, Overdue: r.Overdue, Class: "t-c-gray",
			SubDone: r.SubDone, SubTotal: r.SubTotal,
		}
		if len(r.Tags) > 0 {
			it.Class = layouts.TagClass(r.Tags[0].Key)
		}
		days[i].Items = append(days[i].Items, it) //nolint:gosec // i is clamped to [0, len(days)) above
	}
	return days, nil
}
