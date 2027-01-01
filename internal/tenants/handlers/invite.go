package handlers

import (
	"regexp"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/views"
	"iamhero.dev/pkg/logctx"
)

// invitePath is the address of an invite link. The token is in the query, not
// in the path: paths are logged and kept as a new user's landing page.
const invitePath = "/invite"

const sessionKeyEmail = authmw.SessionKeyEmail

var tokenShape = regexp.MustCompile(`^[0-9a-f]{64}$`)

// RegisterPublicRoutes mounts the invite link. It must come before the group
// that requires sign-in: a signed-out visitor sees what they are invited to
// and is sent through the sign-in and back.
func (h *People) RegisterPublicRoutes(app fiber.Router) {
	app.Get(invitePath, h.open)
	app.Post(invitePath, h.join)
}

// open shows the link and changes nothing: chat apps and mail scanners open
// links too, and would use a one-time link up before the person does.
func (h *People) open(c fiber.Ctx) error {
	token, userID := c.Query("t"), authmw.GetUserIDFromSession(c)
	v, err := h.svc.LookInvite(c.Context(), token, userID)
	if err != nil {
		return err
	}
	if userID == "" && v.State == tenants.InviteOpen {
		authmw.SetAfterLogin(c, invitePath+"?t="+token)
	}
	return h.show(c, v, token, userID)
}

// join uses the link up and opens the shared tenant.
func (h *People) join(c fiber.Ctx) error {
	token := c.FormValue("t")
	sess, userID, err := signedIn(c)
	if err != nil {
		if tokenShape.MatchString(token) { // signed out meanwhile: sign in and come back
			return c.Redirect().Status(fiber.StatusSeeOther).To(invitePath + "?t=" + token)
		}
		return err
	}
	v, err := h.svc.Join(c.Context(), token, userID)
	if err != nil {
		return err
	}
	if v.State != tenants.InviteOpen {
		return h.show(c, v, token, userID)
	}
	logctx.L(c.Context(), h.log).Info("joined a shared tenant", zap.String("userID", userID), zap.String("tenantID", v.TenantID))
	if err := authmw.SwitchTenant(c.Context(), sess, h.svc, userID, v.TenantID); err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/today")
}

func (h *People) show(c fiber.Ctx, v *tenants.InviteView, token, userID string) error {
	d := &views.InviteData{View: *v, Token: token, SignedIn: userID != "", Email: emailOf(session.FromContext(c))}
	status := fiber.StatusOK
	switch v.State {
	case tenants.InviteOpen, tenants.InviteMember:
		names, err := h.names(c.Context(), []string{v.InviterID})
		if err != nil {
			return err
		}
		d.Inviter = names[v.InviterID]
	case tenants.InviteUnknown:
		status = fiber.StatusNotFound
		h.refused(c, v.State, userID)
	default:
		status = fiber.StatusGone
		h.refused(c, v.State, userID)
	}
	// The address holds a credential: not cached, not sent to other sites.
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderReferrerPolicy, "same-origin")
	return render(c, status, views.InvitePage(d))
}

// parseID accepts only a real id: it goes into the answer as an element id.
func parseID(s string) (string, error) {
	id, err := bson.ObjectIDFromHex(s)
	if err != nil {
		return "", errNoSuchInvite
	}
	return id.Hex(), nil
}
