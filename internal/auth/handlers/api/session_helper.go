// Package api provides HTTP handlers for authentication.
// session_helper.go contains the shared session creation logic used by both
// the main auth handler (OAuth/magic-link) and the dev-only login handler.
package api

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"

	"iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/usersession"
)

// SessionStarter records and starts a session (usersession.Service). When a
// handler has none (unit tests), createSession alone is used and no session
// record exists.
type SessionStarter interface {
	Begin(c fiber.Ctx, in usersession.BeginInput) error
	// End drops the record of a session that signs out.
	End(ctx context.Context, userID, id string)
}

// beginSession signs user in: with a starter it regenerates the session id
// and writes the session record; without one it only fills the session.
func beginSession(c fiber.Ctx, starter SessionStarter, u *model.User, method string) error {
	if starter == nil {
		return createSession(c, u.IDHex(), u.IDHex(), u.Email, u.DisplayName, u.AvatarURL)
	}
	return starter.Begin(c, usersession.BeginInput{
		UserID: u.IDHex(), Email: u.Email, DisplayName: u.DisplayName, AvatarURL: u.AvatarURL, Method: method,
	})
}

// createSession populates the Fiber session with the authenticated user's identity.
// It sets all session keys (userID, tenantID, email, displayName, avatarURL) that
// downstream middleware and handlers rely on for authorization and display.
func createSession(c fiber.Ctx, userID, tenantID, email, displayName, avatarURL string) error {
	sess := session.FromContext(c)
	if sess == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "session not available")
	}

	sess.Set(middleware.SessionKeyUserID, userID)
	sess.Set(middleware.SessionKeyTenantID, tenantID)
	sess.Set(middleware.SessionKeyEmail, email)
	sess.Set(middleware.SessionKeyDisplayName, displayName)
	sess.Set(middleware.SessionKeyAvatarURL, avatarURL)

	return nil
}
