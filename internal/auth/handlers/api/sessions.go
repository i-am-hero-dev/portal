// Package api — sessions.go lists the signed-in user's sessions on the
// profile page and revokes them (HERO-74).
package api

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/views"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// SessionManager is what the sessions panel needs from usersession.Service.
type SessionManager interface {
	List(ctx context.Context) ([]*usersession.Session, error)
	Revoke(ctx context.Context, userID, id string) error
}

// SetSessionManager enables the Sessions panel and revoke.
func (h *ViewHandler) SetSessionManager(m SessionManager) { h.sessionMgr = m }

// sessionRows lists the sessions for the profile page, newest first, the
// current one marked. An area-limited session sees only itself: it must not
// learn about, or end, the owner's other devices.
func (h *ViewHandler) sessionRows(c fiber.Ctx) ([]views.SessionRow, error) {
	if h.sessionMgr == nil {
		return nil, nil
	}
	recs, err := h.sessionMgr.List(c.Context())
	if err != nil {
		return nil, err
	}
	info := usersession.InfoFrom(c.Context())
	limited := areascope.From(c.Context()) != nil
	rows := make([]views.SessionRow, 0, len(recs))
	for _, r := range recs {
		current := info != nil && info.RowID == r.ID
		if limited && !current {
			continue
		}
		rows = append(rows, views.SessionRow{
			ID: r.ID, Label: r.Label, IP: r.IP, Method: r.Method, Areas: r.Areas, Current: current,
			Created: r.CreatedAt.UTC().Format("2006-01-02 15:04"), LastSeen: r.LastSeenAt.UTC().Format("2006-01-02 15:04"),
			Expires: r.ExpiresAt.UTC().Format("2006-01-02 15:04"),
		})
	}
	return rows, nil
}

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
	}
	return c.SendStatus(fiber.StatusOK)
}
