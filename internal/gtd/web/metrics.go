// Package web — metrics.go builds the summary cards at the top of Today.
package web

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
)

// todayMetrics counts what the day asks for: the actions available now, the
// ones due today (from the Today list itself, so the numbers agree with
// it), the overdue ones and the inbox items still to process.
func (h *Handler) todayMetrics(c fiber.Ctx, today *ViewPage) ([]Metric, error) {
	snap, err := h.gtd.Snapshot(c.Context())
	if err != nil {
		return nil, err
	}
	counts := snap.Index.Counts()
	inboxCount, err := h.inboxCount(c.Context())
	if err != nil {
		return nil, err
	}
	dueToday := 0
	for gi := range today.Groups {
		for ri := range today.Groups[gi].Rows {
			if today.Groups[gi].Rows[ri].DueToday {
				dueToday++
			}
		}
	}
	return []Metric{
		{Value: counts[gtd.ViewAvailable], Label: "next", Href: "/next"},
		{Value: dueToday, Label: "due today"},
		{Value: counts[gtd.ViewOverdue], Label: "overdue", Href: "/overdue", Alert: counts[gtd.ViewOverdue] > 0},
		{Value: inboxCount, Label: "inbox", Href: "/inbox"},
	}, nil
}
