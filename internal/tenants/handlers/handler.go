// Package handlers serves the tenant switcher: the header fragment that lists
// the tenants of the signed-in user, and the switch itself.
package handlers

import (
	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Handler is the switcher's HTTP side.
type Handler struct {
	svc tenants.Service
	log *zap.Logger
}

// New builds the handler.
func New(svc tenants.Service, log *zap.Logger) *Handler { return &Handler{svc: svc, log: log} }

// RegisterRoutes mounts the two routes. Both need a signed-in browser session;
// an API token has no session to switch (its tenant is fixed when it is made).
func (h *Handler) RegisterRoutes(app fiber.Router) {
	app.Get("/tenants/switcher", h.switcher)
	app.Post("/tenants/switch", h.switchTo)
}

// signedIn returns the session and the user id, or an Unauthorized error. A
// bearer token never reaches here as a session user: the session is what the
// switch writes to.
func signedIn(c fiber.Ctx) (*session.Middleware, string, error) {
	userID := authmw.GetUserIDFromSession(c)
	sess := session.FromContext(c)
	if sess == nil || userID == "" {
		return nil, "", errx.Unauthorized("sign in to switch tenants")
	}
	return sess, userID, nil
}

// switcher answers with the header chips. A user with only their personal
// tenant gets an empty body: there is nothing to switch to, so nothing is drawn.
func (h *Handler) switcher(c fiber.Ctx) error {
	_, userID, err := signedIn(c)
	if err != nil {
		return err
	}
	choices, err := h.svc.Choices(c.Context(), userID)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Type("html")
	if len(choices) < 2 {
		return c.SendString("")
	}
	return templ.Handler(views.Switcher(choices, tenant.Get(c.Context()))).Component.Render(c.Context(), c)
}

// switchTo makes the chosen tenant the current one of this session. A tenant
// the user does not belong to is refused with 403 and the session is left as it
// was: the answer is the same for a tenant that does not exist, so it does not
// tell which tenants exist.
func (h *Handler) switchTo(c fiber.Ctx) error {
	sess, userID, err := signedIn(c)
	if err != nil {
		return err
	}
	want := c.FormValue("tenant")
	if err := authmw.SwitchTenant(c.Context(), sess, h.svc, userID, want); err != nil {
		logctx.L(c.Context(), h.log).Info("tenant switch refused", zap.String("userID", userID))
		return err
	}
	// A plain form post (the switcher form is not boosted): a redirect is a
	// full page load, so every panel re-reads under the new tenant, and a
	// refusal above is a visible error page, not a silent no-op.
	return c.Redirect().Status(fiber.StatusSeeOther).To("/today")
}
