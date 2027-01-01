// Package handlers serves the global task search: GET /search (Enter in the
// search field: a key opens its task, words show the full results page) and
// GET /search/results (the live list inside the search sheet).
package handlers

import (
	"context"
	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/tasksearch"
	"iamhero.dev/internal/tasksearch/views"
)

// Finder is what the handler needs from the search service.
type Finder interface {
	Find(ctx context.Context, q string) (tasksearch.Outcome, error)
}

// Handler is the HTTP face of the search.
type Handler struct{ svc Finder }

// New returns the handler.
func New(svc Finder) *Handler { return &Handler{svc: svc} }

// RegisterRoutes registers the routes on the signed-in group, so tenant and
// token areas are in the request context before the search runs.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/search", h.page)
	r.Get("/search/results", h.results)
}

// page is where the search form submits. A key that resolves goes straight to
// the task; otherwise the results page shows the list. A refresh of an open page
// never jumps: a task that got the searched key meanwhile is its first row.
func (h *Handler) page(c fiber.Ctx) error {
	q := clamp(c.Query("q"))
	out, err := h.svc.Find(c.Context(), q)
	if err != nil {
		return err
	}
	if out.Jump != "" && c.Get("HX-Target") != views.PageResultsID {
		// The id is an ObjectID hex from storage, so the path is safe to build.
		return c.Redirect().Status(fiber.StatusSeeOther).To("/tasks/" + out.Jump)
	}
	return render(c, views.Page(q, out.Hits, out.Pending))
}

// results is the fragment the sheet swaps in while typing. It never redirects:
// a key shows its task as the first row, and Enter does the jump.
func (h *Handler) results(c fiber.Ctx) error {
	q := clamp(c.Query("q"))
	out, err := h.svc.Find(c.Context(), q)
	if err != nil {
		return err
	}
	return render(c, views.Results(q, out.Hits, out.Pending))
}

// clamp cuts the query to what the service accepts. The field already has a
// maxlength; only a hand-made URL is longer, and it should get a results page
// for the first part rather than a bare validation error on a full page.
func clamp(q string) string {
	if r := []rune(q); len(r) > tasksearch.MaxQueryRunes {
		return string(r[:tasksearch.MaxQueryRunes])
	}
	return q
}

func render(c fiber.Ctx, comp templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return comp.Render(c.Context(), c)
}
