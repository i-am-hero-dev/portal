package handlers

import (
	"fmt"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
)

// RouteHandler serves the routing panel on the project page (HTMX partials).
type RouteHandler struct {
	svc agentevent.Routes
}

// NewRoutes creates the handler.
func NewRoutes(svc agentevent.Routes) *RouteHandler { return &RouteHandler{svc: svc} }

// RegisterRoutes registers the panel on the protected group.
func (h *RouteHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/agent-routes", h.show)
	r.Post("/projects/:id/agent-routes", h.add)
	r.Delete("/projects/:id/agent-routes/:rid", h.remove)
	r.Post("/projects/:id/agent-routes/:rid/confirm", h.confirm)
	r.Post("/projects/:id/agent-routes/:rid/reject", h.reject)
}

// requireOwnerSession lets only the owner's signed-in browser session
// answer a proposed repo (HERO-271): an API token (the proposer itself)
// gets 403, and so does the shared demo, where there is no machine to
// protect and nobody to ask.
func requireOwnerSession(c fiber.Ctx) error {
	if tokenhandlers.TokenFromContext(c.Context()) != nil {
		return errx.Forbidden("confirming or rejecting a repo is for the owner's signed-in session only")
	}
	if demomode.Active(c.Context()) {
		return errx.Forbidden(demomode.RestrictedMessage)
	}
	return nil
}

// confirm makes a pending repo the project's and says how many past events it linked.
func (h *RouteHandler) confirm(c fiber.Ctx) error {
	if err := requireOwnerSession(c); err != nil {
		return err
	}
	pid, err := projectID(c)
	if err != nil {
		return err
	}
	_, n, err := h.svc.ConfirmRepo(c.Context(), pid, c.Params("rid"))
	if err != nil {
		return err
	}
	return h.render(c, pid, fmt.Sprintf("repo confirmed - linked %d events of the last 30 days", n))
}

// reject deletes a pending repo.
func (h *RouteHandler) reject(c fiber.Ctx) error {
	if err := requireOwnerSession(c); err != nil {
		return err
	}
	pid, err := projectID(c)
	if err != nil {
		return err
	}
	if err := h.svc.RejectRepo(c.Context(), pid, c.Params("rid")); err != nil {
		return err
	}
	return h.render(c, pid, "repo rejected")
}

// projectID parses the path id before it goes into any URL of the panel.
func projectID(c fiber.Ctx) (string, error) {
	id, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return "", errx.Validation("invalid project id")
	}
	return id.Hex(), nil
}

func (h *RouteHandler) show(c fiber.Ctx) error {
	pid, err := projectID(c)
	if err != nil {
		return err
	}
	return h.render(c, pid, "")
}

// add stores a rule and re-renders the panel with how many past events it
// caught. An invalid rule is a 422 with a message the form shows (X-Error).
func (h *RouteHandler) add(c fiber.Ctx) error {
	pid, err := projectID(c)
	if err != nil {
		return err
	}
	var n int
	if kind := c.FormValue("kind"); kind == model.RouteGitRemote {
		_, n, err = h.svc.AddRepo(c.Context(), pid, c.FormValue("pattern"), c.FormValue("label"))
	} else {
		_, n, err = h.svc.AddRoute(c.Context(), pid, kind, c.FormValue("pattern"))
	}
	if err != nil {
		return err
	}
	return h.render(c, pid, fmt.Sprintf("rule added - linked %d events of the last 30 days", n))
}

func (h *RouteHandler) remove(c fiber.Ctx) error {
	pid, err := projectID(c)
	if err != nil {
		return err
	}
	if err := h.svc.DeleteRoute(c.Context(), pid, c.Params("rid")); err != nil {
		return err
	}
	return h.render(c, pid, "rule deleted")
}

func (h *RouteHandler) render(c fiber.Ctx, pid, note string) error {
	list, err := h.svc.ListRoutes(c.Context(), pid)
	if err != nil {
		return err
	}
	v := views.RoutesView{ProjectID: pid, Events: list.Events, Note: note}
	for i := range list.Routes {
		r := &list.Routes[i]
		v.Routes = append(v.Routes, views.RouteRow{ID: r.ID.Hex(), Kind: r.Kind, Pattern: r.Pattern, Label: r.Label,
			Pending: r.IsPending(), ProposedBy: r.ProposedBy})
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return views.Routes(v).Render(c.Context(), c.Response().BodyWriter())
}
