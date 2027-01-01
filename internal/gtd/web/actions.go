// Package web — actions.go handles row actions and perspective/review forms.
package web

import (
	"errors"
	"net/url"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// checkoff completes (done=true) or reopens (done=false) a task and swaps
// its row. Reopening goes back to the first status of the workflow ("todo").
//
// Completing a task with open subtasks (HERO-131) does not close it: the row
// comes back unchecked with the open subtasks named and a "Close anyway"
// button, which repeats the request with confirm=1.
func (h *Handler) checkoff(c fiber.Ctx) error {
	status := "todo"
	if c.Query("done") == "true" {
		status = taskmodel.StatusDone
	}
	in := &task.UpdateInput{Status: &status, Checkoff: true, CloseWithOpenSubtasks: c.Query("confirm") == "1"}
	if _, err := h.tasks.Update(c.Context(), c.Params("id"), in); err != nil {
		var open *task.OpenSubtasksError
		if errors.As(err, &open) {
			return h.renderRowWith(c, func(r *TaskRow) { r.ConfirmClose = open.Error() })
		}
		return err
	}
	return h.renderRow(c)
}

// flag toggles the flag and swaps the row.
func (h *Handler) flag(c fiber.Ctx) error {
	on := c.Query("on") == "true"
	if _, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{Flagged: &on}); err != nil {
		return err
	}
	return h.renderRow(c)
}

func (h *Handler) renderRow(c fiber.Ctx) error { return h.renderRowWith(c, nil) }

// renderRowWith renders the row after edit adjusts it (nil = as is).
func (h *Handler) renderRowWith(c fiber.Ctx, edit func(*TaskRow)) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	snap, err := h.gtd.Snapshot(c.Context())
	if err != nil {
		return err
	}
	if edit == nil {
		changed(c) // a refused change is none: reading the list again would take its question away
	}
	// The swapped-in row keeps its "1/3" counter.
	row := []TaskRow{rowFor(t, snap)}
	if c.Query("review") == "1" {
		asReviewRow(&row[0], t, utc.Now())
	}
	h.addSubtaskCounts(c.Context(), row)
	h.addLiveness(c.Context(), row)
	h.addDelivery(c.Context(), row)
	h.addHolds(c.Context(), row)
	if edit != nil {
		edit(&row[0])
	}
	return render(c, TaskRowItem(row[0]))
}

// savePerspective stores the current view + narrowing as a perspective and
// sends the browser to it.
func (h *Handler) savePerspective(c fiber.Ctx) error {
	q, _ := url.ParseQuery(c.FormValue("filter"))
	f := gtd.Filter{View: c.FormValue("view"), Tag: q.Get("tag"), ProjectID: q.Get("project"), Status: q.Get("status"), Search: q.Get("q"), Unclaimed: q.Get("unclaimed") == "true", Mine: q.Get("mine") == "true", Tier: q.Get("tier")}
	// An invalid tier would make the saved perspective a 422 page on every
	// visit: refuse it now, with the allowed names.
	if f.Tier != "" {
		snap, err := h.gtd.Snapshot(c.Context())
		if err != nil {
			return err
		}
		tix, err := h.buildTierIndex(c.Context(), snap)
		if err != nil {
			return err
		}
		if err = tix.checkSave(f); err != nil {
			return err
		}
	}
	p, err := h.gtd.SavePerspective(c.Context(), c.FormValue("name"), f)
	if err != nil {
		return err
	}
	c.Set("HX-Redirect", "/perspectives/"+p.ID.Hex())
	return c.SendStatus(fiber.StatusCreated)
}

func (h *Handler) perspectivePage(c fiber.Ctx) error {
	p, err := h.gtd.Perspective(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	f := perspectiveFilter(c, p.Filter)
	page, _, err := h.listPage(c, f, p.Name, "/perspectives/"+p.ID.Hex())
	if err != nil {
		return err
	}
	page.PerspectiveID, page.Empty = p.ID.Hex(), "Nothing matches this perspective."
	return render(c, ViewPageTemplate(page))
}

func (h *Handler) deletePerspective(c fiber.Ctx) error {
	if err := h.gtd.DeletePerspective(c.Context(), c.Params("id")); err != nil {
		return err
	}
	c.Set("HX-Redirect", "/next")
	return c.SendStatus(fiber.StatusOK)
}
