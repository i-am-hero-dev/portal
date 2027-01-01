// Package handlers serves the owner-only admin page.
package handlers

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/owneremail"
)

// EmailLookup finds the e-mail of a signed-in user by id.
type EmailLookup func(ctx context.Context, userID string) (string, error)

// Gate lets only the owner through: a browser session whose account e-mail is
// in the owner list (the same list as feedback, FEEDBACK_ADMIN_EMAILS).
// Everyone else gets 404, not 401 or 403, so the page does not admit that it
// exists: visitors who are not signed in, signed-in users who are not the
// owner, API / MCP / runner tokens (any request carrying a bearer header) and
// sign-ins limited to areas. A failed e-mail lookup closes the page too.
func Gate(admins []string, email EmailLookup) fiber.Handler {
	owners := owneremail.Normalize(admins)
	return func(c fiber.Ctx) error {
		if !isOwner(c, owners, email) {
			return errx.NotFound("page not found")
		}
		return c.Next()
	}
}

func isOwner(c fiber.Ctx, owners []string, email EmailLookup) bool {
	if len(owners) == 0 || email == nil {
		return false
	}
	// A token is never an owner session, even if its account is the owner's:
	// the page reads every account, which a leaked token must not unlock.
	if strings.HasPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ") {
		return false
	}
	// An area-limited sign-in sees part of one account, never the whole site.
	if areascope.From(c.Context()) != nil {
		return false
	}
	uid := authmw.GetUserIDFromSession(c)
	if uid == "" {
		return false
	}
	addr, err := email(c.Context(), uid)
	if err != nil {
		return false
	}
	return owneremail.Is(owners, addr)
}
