package usersession

import (
	"context"
	"errors"
	"net/url"
	pathpkg "path"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// touchDebounce is how often a session's lastSeenAt is written (same
// rhythm as the per-user LastSeen middleware).
const touchDebounce = 5 * time.Minute

// scopedBlocked are the pages an area-limited session may not use: they
// mint credentials or reach outside the limit (a new API token or an OAuth
// grant with "all areas", a webhook that forwards every task, the
// subscription). Signing out and everything in the areas stays open.
//
// Settings → Runners is one of them: approving a pairing mints a runner
// token for the whole tenant, and the page shows every project's endpoints
// and run folders (HERO-156 review).
//
// HERO-325 /auth/link (links an OAuth identity = takeover), HERO-331
// /app/github (binds a GitHub App installation), HERO-333 /profile/vaults
// (vault enrol codes) and HERO-351 /push (device subscriptions that receive
// every area's run metadata) were missing and are blocked here.
//
// The tenants page and an invite link let people into a whole workspace, or
// the person into another one.
var scopedBlocked = []string{"/settings/tokens", "/api/tokens", "/settings/webhooks", "/settings/pages", "/oauth/authorize", "/billing", "/api/billing", "/settings/runners", "/settings/hook-login", "/settings/calibration", "/auth/link", "/app/github", "/profile/vaults", "/push", "/tenants", "/settings/tenants", "/invite"}

// ProjectResolver turns areas into the projects in them (project.Service).
type ProjectResolver interface {
	ProjectIDsInAreas(ctx context.Context, areas []string) ([]bson.ObjectID, error)
}

// Guard returns the middleware that ties the Redis session to its record.
// Register it right after TenantInjection:
//
//   - a session whose record is gone or expired is destroyed and the request
//     continues without a tenant, so RequireAuth answers 401 (a revoke
//     therefore works on the next request);
//   - a session limited to areas gets an areascope, exactly like an
//     area-limited API token, so the project/task storages filter for it;
//   - sessions without a record (created before this existed) pass: the
//     Redis idle timeout still ends them.
func Guard(svc *Service, projects ProjectResolver, rdb *redis.Client, log *zap.Logger) fiber.Handler {
	return func(c fiber.Ctx) error {
		sess := session.FromContext(c)
		userID := authmw.GetUserIDFromSession(c)
		if sess == nil || userID == "" {
			return c.Next()
		}
		rowID, _ := sess.Get(SessionKeyRowID).(string)
		if rowID == "" {
			return c.Next()
		}
		rec, err := svc.Active(c.Context(), rowID)
		if err == nil && rec.TenantID != userID {
			err = ErrNotFound // a record that is not this user's is as good as none
		}
		if errors.Is(err, ErrNotFound) {
			if derr := sess.Destroy(); derr != nil {
				logctx.L(c.Context(), log).Warn("destroy revoked session failed", zap.Error(derr))
			}
			c.SetContext(tenant.Set(c.Context(), ""))
			return c.Next()
		}
		if err != nil {
			return err // fail closed: cannot tell whether the session is valid
		}
		touch(c.Context(), svc, rdb, rec.ID, log)

		ctx := WithInfo(c.Context(), &Info{RowID: rec.ID, ExpiresAt: rec.ExpiresAt, Areas: rec.Areas, Demo: rec.Method == demomode.Method})
		if rec.Method == demomode.Method {
			// The banner and the restricted-route check read this flag; it
			// comes from the record, never from anything the browser sends.
			ctx = demomode.With(ctx)
		}
		if rec.Scoped() {
			if blockedForScoped(c.Path()) {
				return errx.Forbidden("this sign-in is limited to " + strings.Join(rec.Areas, ", ") + " and cannot open this page")
			}
			ids, err := projects.ProjectIDsInAreas(ctx, rec.Areas)
			if err != nil {
				return err
			}
			ctx = areascope.With(ctx, &areascope.Scope{Areas: rec.Areas, ProjectIDs: ids})
		}
		c.SetContext(ctx)
		return c.Next()
	}
}

// blockedForScoped reports whether an area-limited session may not open
// path. Fiber routes case-insensitively and ignores a trailing slash (and
// the path may carry duplicate slashes, dot segments or %-escapes), so a
// check on the raw string would let /Settings/Tokens or /settings/tokens/ in
// (HERO-251). Both the raw and the %-decoded path are normalised first
// (lower case, path.Clean, no trailing slash) and either one hitting a
// blocked prefix blocks.
func blockedForScoped(path string) bool {
	forms := []string{normalizePath(path)}
	if dec, err := url.PathUnescape(path); err == nil && dec != path {
		forms = append(forms, normalizePath(dec))
	}
	for _, f := range forms {
		for _, p := range scopedBlocked {
			if strings.HasPrefix(f, p) { // prefix, as before: /billing also covers /billing/portal
				return true
			}
		}
	}
	return false
}

// normalizePath lower-cases, cleans ("//", "/./", "/../") and strips the
// trailing slash, the way the router will see the path.
func normalizePath(p string) string {
	p = pathpkg.Clean("/" + strings.ToLower(p))
	return strings.TrimSuffix(p, "/")
}

// touch updates lastSeenAt at most once per touchDebounce: a Redis SetNX
// decides, so the common request costs one Redis round trip and no Mongo write.
func touch(ctx context.Context, svc *Service, rdb *redis.Client, id string, log *zap.Logger) {
	set, err := rdb.SetNX(ctx, "sessSeen:"+id, "1", touchDebounce).Result() //nolint:staticcheck // SetNX is the atomic check-and-set we want
	if err != nil {
		logctx.L(ctx, log).Debug("session touch debounce failed", zap.Error(err))
		return
	}
	if !set {
		return
	}
	if err := svc.Touch(ctx, id); err != nil {
		logctx.L(ctx, log).Warn("touch session failed", zap.String("id", id), zap.Error(err))
	}
}
