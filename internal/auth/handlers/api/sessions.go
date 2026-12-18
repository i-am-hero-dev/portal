// Package api — sessions.go revokes a signed-in browser from the Access page.
package api

import (
	"context"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// SessionManager is what revoking a session needs from usersession.Service.
type SessionManager interface {
	List(ctx context.Context) ([]*usersession.Session, error)
	Revoke(ctx context.Context, userID, id string) error
}

// SetSessionManager enables revoking a session.
func (h *ViewHandler) SetSessionManager(m SessionManager) { h.sessionMgr = m }

// RevokeSession handles DELETE /auth/sessions/:id. Revoking another device
// answers with an empty body (htmx removes the row); revoking this one signs
// this browser out and sends it to the login page.
func (h *ViewHandler) RevokeSession(c fiber.Ctx) error {
	if h.sessionMgr == nil {
		return errx.NotFound("sessions are not available")
	}
	id := strings.TrimSpace(c.Params("id"))
	info := usersession.InfoFrom(c.Context())
	current := info != nil && info.RowID == id
	if areascope.From(c.Context()) != nil && !current {
		return errx.Forbidden("a limited sign-in can only end itself")
	}
	if err := h.sessionMgr.Revoke(c.Context(), authmw.GetUserIDFromSession(c), id); err != nil {
		return err
	}
	if current {
		if sess := session.FromContext(c); sess != nil {
			if err := sess.Destroy(); err != nil {
				return err
			}
		}
		c.Set("HX-Redirect", "/login")
	} else if fromAccessPage(c) {
		// The Browsers card has a count in its header: draw the page again
		// instead of removing one row. Other callers keep the empty answer.
		c.Set("HX-Redirect", "/settings/access")
	}
	return c.SendStatus(fiber.StatusOK)
}

// fromAccessPage reports whether an htmx request was sent from the Access
// page (htmx puts the page's address in HX-Current-URL).
func fromAccessPage(c fiber.Ctx) bool {
	u, err := url.Parse(c.Get("HX-Current-URL"))
	return err == nil && u.Path == "/settings/access"
}
