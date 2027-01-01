package middleware

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// MemberChecker says whether a user belongs to a tenant (both hex ids). The
// tenants registry implements it; the middleware only needs this one question.
type MemberChecker interface {
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
}

// CurrentTenant is the tenant a signed-in request works in: the one the user
// switched to (kept in the session, never in the URL), or their personal
// tenant, whose id is their own id. The session value is only a request: it is
// checked against the registry on every request, so a user who was removed
// from a tenant, or a forged session value, falls back to the personal tenant
// at once. The personal tenant needs no lookup.
//
// A failing registry is an error, not a silent fallback to personal: the
// request would otherwise show the wrong data under the right tenant's name.
func CurrentTenant(ctx context.Context, sess *session.Middleware, userID string, members MemberChecker, log *zap.Logger) (string, error) {
	if sess == nil || members == nil {
		return userID, nil
	}
	want, _ := sess.Get(SessionKeyTenantID).(string)
	if want == "" || want == userID {
		return userID, nil
	}
	ok, err := members.IsMember(ctx, want, userID)
	if err != nil {
		return "", err
	}
	if !ok {
		// Removed from it (or never in it): go back to the personal tenant and
		// forget the stale choice so the next request does not ask again.
		logctx.L(ctx, log).Info("session tenant is not the user's: back to personal", zap.String("userID", userID))
		sess.Set(SessionKeyTenantID, userID)
		return userID, nil
	}
	return want, nil
}

// SwitchTenant makes tenantID the current tenant of the session, after the
// membership check. It is the one place that does it, so the switcher and a
// task link that lands in another tenant cannot differ: a tenant the user
// does not belong to (or that does not exist) is Forbidden and the session is
// left as it was.
func SwitchTenant(ctx context.Context, sess *session.Middleware, members MemberChecker, userID, tenantID string) error {
	if sess == nil || members == nil || userID == "" {
		return errx.Unauthorized("sign in to switch tenants")
	}
	ok, err := members.IsMember(ctx, tenantID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return errx.Forbidden("you are not a member of that tenant")
	}
	sess.Set(SessionKeyTenantID, tenantID)
	return nil
}

// TenantInjection sets the tenant and the actor of a signed-in request. The
// tenant is the current tenant of the session (see CurrentTenant); the actor
// is always the person, whichever tenant they work in. members may be nil,
// which keeps every request in the personal tenant.
func TenantInjection(members MemberChecker, log *zap.Logger) fiber.Handler {
	return func(c fiber.Ctx) error {
		userID := GetUserIDFromSession(c)
		if userID != "" {
			tid, err := CurrentTenant(c.Context(), session.FromContext(c), userID, members, log)
			if err != nil {
				return err
			}
			ctx := tenant.Set(c.Context(), tid)
			// A signed-in session is the person themself: say so explicitly,
			// so owner-only writes can tell it from a context with no actor.
			// The API token middleware runs later and replaces this actor.
			c.SetContext(actor.WithPerson(actor.Set(ctx, actor.Actor{ID: userID, Type: actor.TypeUser}), userID))
		}
		return c.Next()
	}
}
