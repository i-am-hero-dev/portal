package handlers

import (
	"errors"

	"iamhero.dev/pkg/errx"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/utc"
)

// RegisterProtectedRoutes registers Settings → Runners on the session group.
// /settings/ is outside the API token paths, so neither an API token nor a
// runner token can approve a pairing or revoke a runner.
func (h *Handler) RegisterProtectedRoutes(r fiber.Router) {
	r.Get("/settings/runners", h.page)
	r.Get("/settings/runners/code", h.code)
	r.Post("/settings/runners/decide", h.decide)
	r.Post("/settings/runners/:id/revoke", h.revoke)
	r.Get("/settings/runners/panel", h.panel)
	r.Post("/settings/runners/:id/folders/remove", h.removeFolder)
	r.Post("/settings/runners/:id/default-login", h.setDefaultLogin)
	h.registerRunPages(r)
	r.Post("/settings/runners/endpoint", h.setEndpoint)
	r.Post("/settings/runners/defaults", h.setDefaults)
	r.Post("/settings/runners/defaults/:key/clear", h.clearDefaults)
	r.Post("/settings/runners/endpoint/:key/clear", h.clearEndpoint)
}

func renderHTML(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}

// data loads the runner list into d.
func (h *Handler) data(c fiber.Ctx, d *views.PageData) error {
	rs, err := h.svc.List(c.Context())
	if err != nil {
		return err
	}
	d.Runners, d.Now = rs, utc.Now()
	d.LimitWarnings = h.warningTexts(c.Context())
	if d.RevokedCount, err = h.svc.CountRevoked(c.Context()); err != nil {
		return err
	}
	// Revoked runners are read only when the page asked for them (HERO-245).
	if d.ShowRevoked {
		if d.Revoked, err = h.svc.ListRevoked(c.Context()); err != nil {
			return err
		}
	}
	if h.endpoints != nil {
		if d.Endpoints, err = h.endpoints.List(c.Context()); err != nil {
			return err
		}
	}
	// The project keys feed the defaults form too, so they come from
	// whichever feature is on (HERO-214).
	switch {
	case h.endpoints != nil:
		ps, perr := h.endpoints.Projects(c.Context())
		if perr != nil {
			return perr
		}
		for _, p := range ps {
			d.ProjectKeys = append(d.ProjectKeys, p.Key)
		}
	case h.defaults != nil:
		if d.ProjectKeys, err = h.defaults.ProjectKeys(c.Context()); err != nil {
			return err
		}
	}
	if h.defaults != nil {
		if d.Defaults, err = h.defaults.List(c.Context()); err != nil {
			return err
		}
		if d.ProjectRepos, err = h.defaults.ProjectRepos(c.Context()); err != nil {
			return err
		}
	}
	return nil
}

// page is the full page. A ?code= in the link is ignored on purpose
// (HERO-263): a pairing that opens by itself on a link lets anyone who can
// get the owner to click a link (with their own machine's code in it) walk
// them to an Approve button. The owner types the code the machine shows, so
// approving is always a deliberate act with the machine in front of them.
func (h *Handler) page(c fiber.Ctx) error {
	d := views.PageData{}
	// ?revoked=1 lists revoked runners too; any other value is a 422.
	switch c.Query("revoked") {
	case "", "0":
	case "1":
		d.ShowRevoked = true
	default:
		return errx.Validation("revoked must be 1 or omitted")
	}
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPage(d))
}

// code answers the code form with the pending pairing (or the reason why not).
func (h *Handler) code(c fiber.Ctx) error {
	d := h.lookup(c, c.Query("code"))
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

// lookup turns a typed code into page data: the pairing, or an error line.
func (h *Handler) lookup(c fiber.Ctx, code string) views.PageData {
	p, err := h.svc.Pending(c.Context(), code)
	if err != nil {
		return views.PageData{Code: code, Error: pairError(err)}
	}
	return views.PageData{Pending: p, PendingCode: FormatCode(p.Code)}
}

func (h *Handler) decide(c fiber.Ctx) error {
	approve := c.FormValue("approve") == "true"
	d := views.PageData{Notice: "Denied. The machine was told no."}
	if approve {
		d.Notice = "Approved. The machine finishes pairing within a few seconds."
	}
	if err := h.svc.Decide(c.Context(), service.NormalizeCode(c.FormValue("code")), approve); err != nil {
		d = views.PageData{Error: pairError(err)}
	}
	// The page may have been opened from the ?code= link: drop it, so a
	// reload does not say "already approved or denied".
	c.Set("HX-Replace-Url", "/settings/runners")
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

func (h *Handler) revoke(c fiber.Ctx) error {
	if err := h.svc.Revoke(c.Context(), c.Params("id")); err != nil {
		return err
	}
	if id, perr := bson.ObjectIDFromHex(c.Params("id")); perr == nil && h.runs != nil {
		if err := h.runs.EndRunner(c.Context(), id); err != nil {
			h.log.Error("end runs of a revoked runner", zap.Error(err))
		}
	}
	d := views.PageData{Notice: "Runner revoked."}
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

// pairError is the line shown for a failed lookup or decision. Other errors
// are not spelled out on the page; they are logged by the error handler.
func pairError(err error) string {
	switch {
	case errors.Is(err, runner.ErrPairNotFound):
		return "No machine is waiting with this code. Codes last 10 minutes: run iamhero connect again."
	case errors.Is(err, runner.ErrPairDecided):
		return "This code was already approved or denied."
	case errors.Is(err, runner.ErrRateLimited):
		return "Too many tries. Wait a few minutes."
	}
	return "Could not check the code. Try again."
}

// SetEndpoints enables the model endpoint panel (HERO-158).
func (h *Handler) SetEndpoints(e *service.Endpoints) { h.endpoints = e }

func (h *Handler) setEndpoint(c fiber.Ctx) error {
	if h.endpoints == nil {
		return fiber.ErrNotFound
	}
	d := views.PageData{Notice: "Model endpoint saved."}
	if err := h.endpoints.Set(c.Context(), c.FormValue("project"), c.FormValue("base"), c.FormValue("key")); err != nil {
		var de *errx.Error
		if !errors.As(err, &de) || de.Kind() == errx.KindInternal {
			return err
		}
		d = views.PageData{EndpointErr: de.Error(), EndpointProject: c.FormValue("project"), EndpointBase: c.FormValue("base")}
	}
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

func (h *Handler) clearEndpoint(c fiber.Ctx) error {
	if h.endpoints == nil {
		return fiber.ErrNotFound
	}
	if err := h.endpoints.Clear(c.Context(), c.Params("key")); err != nil {
		return err
	}
	d := views.PageData{Notice: "Model endpoint removed."}
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}
