package handlers

import (
	"context"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"go.uber.org/zap"

	"iamhero.dev/internal/live"
	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Registry is what the tenants page and the invite link need: the shared
// tenants themselves and, for the switch after joining, who is a member.
type Registry interface {
	tenants.Inviter
	tenants.Leaver
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
}

// Names gives the display names of these people by user id, in one read; a
// person without a name is left out. A name is all one member sees of another:
// never the e-mail.
type Names func(ctx context.Context, userIDs []string) (map[string]string, error)

// People is the HTTP side of sharing a tenant: Settings → Tenants (make one,
// see who is in it, hand out invite links) and the link itself (/invite).
type People struct {
	svc     Registry
	names   Names
	baseURL string
	log     *zap.Logger
}

// NewPeople builds the handler. baseURL is the public address of the app: the
// invite link starts with it.
func NewPeople(svc Registry, names Names, baseURL string, log *zap.Logger) *People {
	return &People{svc: svc, names: names, baseURL: baseURL, log: log}
}

// RegisterRoutes mounts the tenants page. Every route needs a signed-in
// browser: a key never invites anybody.
func (h *People) RegisterRoutes(r fiber.Router) {
	r.Get("/settings/tenants", h.page)
	r.Post("/settings/tenants", h.create)
	r.Post("/settings/tenants/:id/invites", h.invite)
	r.Delete("/settings/tenants/:id/invites/:invite", h.cancel)
	r.Delete("/settings/tenants/:id/members/:member", h.remove)
	r.Post("/settings/tenants/:id/leave", h.leave)
}

func (h *People) page(c fiber.Ctx) error {
	_, userID, err := signedIn(c)
	if err != nil {
		return err
	}
	list, err := h.svc.Shared(c.Context(), userID)
	if err != nil {
		return err
	}
	var ids []string
	for i := range list {
		for _, m := range list[i].Members {
			ids = append(ids, m.UserID.Hex())
		}
	}
	names, err := h.names(c.Context(), ids)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return render(c, fiber.StatusOK, views.TenantsPage(views.NewTenants(list, names, userID)))
}

// create makes a shared tenant. The page is loaded anew: the switcher in the
// header has a new chip.
func (h *People) create(c fiber.Ctx) error {
	_, userID, err := signedIn(c)
	if err != nil {
		return err
	}
	if _, err := h.svc.CreateShared(c.Context(), userID, c.FormValue("name")); err != nil {
		return err
	}
	c.Set("HX-Redirect", "/settings/tenants")
	return c.SendStatus(fiber.StatusNoContent)
}

// invite answers with the new link. It is shown this once: the hub keeps only
// a hash of its token.
func (h *People) invite(c fiber.Ctx) error {
	_, userID, err := signedIn(c)
	if err != nil {
		return err
	}
	token, inv, err := h.svc.Invite(c.Context(), c.Params("id"), userID)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	refreshList(c)
	return render(c, fiber.StatusOK, views.NewLink(views.NewLinkData(inv, h.baseURL+invitePath+"?t="+token)))
}

// cancel removes an open link, and the panel that still shows it.
func (h *People) cancel(c fiber.Ctx) error {
	_, userID, err := signedIn(c)
	if err != nil {
		return err
	}
	id, err := parseID(c.Params("invite"))
	if err != nil {
		return err
	}
	refreshList(c) // also after a refusal: then the row on the page is an old one
	if err := h.svc.CancelInvite(c.Context(), c.Params("id"), userID, id); err != nil {
		return err
	}
	return render(c, fiber.StatusOK, views.LinkGone(id))
}

// refreshList makes the page that sent the request read its list again at
// once; the other open pages hear it on the live stream.
func refreshList(c fiber.Ctx) { c.Set("HX-Trigger", "settings-list-"+live.ListTenants) }

func render(c fiber.Ctx, status int, page templ.Component) error {
	c.Status(status).Type("html", "utf-8")
	return page.Render(c.Context(), c)
}

// emailOf is the address the browser is signed in with: the person joining
// sees which of their accounts it will be.
func emailOf(sess *session.Middleware) string {
	if sess == nil {
		return ""
	}
	email, _ := sess.Get(sessionKeyEmail).(string)
	return email
}

func (h *People) refused(c fiber.Ctx, state tenants.InviteState, userID string) {
	logctx.L(c.Context(), h.log).Info("invite not usable", zap.String("state", string(state)), zap.String("userID", userID))
}

var errNoSuchInvite = errx.NotFound("This invite link does not exist")
