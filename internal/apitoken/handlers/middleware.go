// Package handlers — middleware.go authenticates "Authorization: Bearer ihr_…"
// requests and enforces token scopes.
package handlers

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// tokenPaths are the only path prefixes a token may call. Everything else —
// billing, token management, HTML pages — needs a browser session, so a
// leaked agent token cannot mint new tokens or change the subscription.
var tokenPaths = []string{"/api/v1", "/api/projects", "/mcp"}

// TokenAllowedPath reports whether a token may call path. The match is by
// path segment: "/api/projects" and "/api/projects/x" pass, "/api/projectsX"
// and "/mcpfoo" do not (a plain prefix test let sibling routes through).
func TokenAllowedPath(path string) bool {
	for _, p := range tokenPaths {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// tokenForbiddenWrite reports the one write a token may never do over REST:
// DELETE of a whole project or task (/api/projects/:id, /api/v1/tasks/:id).
// A leaked write token could otherwise wipe an account; deleting is a
// signed-in person's action (HERO-264). Everything else a write token does
// stays as it was. Matching is by segment and case-insensitive, as the router
// is, so /API/V1/Tasks/x/ is not a way around it.
func tokenForbiddenWrite(method, path string) bool {
	if method != fiber.MethodDelete {
		return false
	}
	segs := strings.Split(strings.Trim(strings.ToLower(path), "/"), "/")
	switch {
	case len(segs) >= 3 && segs[0] == "api" && segs[1] == "v1":
		segs = segs[2:]
	case len(segs) >= 2 && segs[0] == "api":
		segs = segs[1:]
	default:
		return false
	}
	return len(segs) == 2 && (segs[0] == "tasks" || segs[0] == "projects")
}

// isMCPPath is the MCP endpoint itself. A prefix test would also match
// /mcpfoo or /mcp/anything, which would skip the run-token and scope checks
// for paths that are not the MCP route (HERO-220). The trailing slash is the
// same route (fiber is not strict about it).
func isMCPPath(path string) bool { return path == "/mcp" || path == "/mcp/" }

// requiredScope maps the HTTP method to a scope. MCP is POST-only JSON-RPC,
// so read-only MCP tools re-check the scope themselves (see ScopeFromContext).
func requiredScope(method string) string {
	switch method {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return model.ScopeTasksRead
	}
	return model.ScopeTasksWrite
}

type tokenCtxKey struct{}

// ProjectResolver turns a token's areas into the projects it may touch.
type ProjectResolver interface {
	ProjectIDsInAreas(ctx context.Context, areas []string) ([]bson.ObjectID, error)
}

// Middleware authenticates bearer tokens. Requests without a bearer header
// pass through untouched (session auth handles them). On success it sets the
// tenant and actor in the request context, so RequireAuth and the services
// work exactly as for a signed-in user.
func Middleware(svc apitoken.Service, projects ProjectResolver) fiber.Handler {
	return func(c fiber.Ctx) error {
		header := c.Get(fiber.HeaderAuthorization)
		if !strings.HasPrefix(header, "Bearer ") {
			return c.Next()
		}
		if !TokenAllowedPath(c.Path()) {
			return errx.Forbidden("api tokens cannot access this endpoint")
		}
		if tokenForbiddenWrite(c.Method(), c.Path()) {
			return errx.Forbidden("deleting a project or task needs a signed-in session, not an api token")
		}
		tok, err := svc.Authenticate(apitoken.WithClientIP(c.Context(), c.IP()), strings.TrimSpace(strings.TrimPrefix(header, "Bearer ")))
		if err != nil {
			return err
		}
		if tok.IsRun() && !isMCPPath(c.Path()) {
			// A run token (HERO-165) works only through the MCP run gate.
			return errx.Forbidden("a run token can only call /mcp")
		}
		if !isMCPPath(c.Path()) && !tok.HasScope(requiredScope(c.Method())) {
			return errx.Forbidden("api token lacks the " + requiredScope(c.Method()) + " scope")
		}
		ctx := tenant.Set(c.Context(), tok.TenantID)
		ctx = actor.Set(ctx, actor.Actor{ID: tok.ID.Hex(), Type: actor.Type(tok.ActorType), Name: tok.Name})
		if len(tok.Areas) > 0 {
			// Resolve the areas to project ids now, once per request, so the
			// task storage can filter on projectID without a lookup per query.
			ids, err := projects.ProjectIDsInAreas(ctx, tok.Areas)
			if err != nil {
				return err
			}
			ctx = areascope.With(ctx, &areascope.Scope{Areas: tok.Areas, ProjectIDs: ids})
		}
		c.SetContext(WithToken(ctx, tok))
		return c.Next()
	}
}

// TokenFromContext returns the token that authenticated the request, or nil
// for session-authenticated requests.
func TokenFromContext(ctx context.Context) *model.Token {
	t, _ := ctx.Value(tokenCtxKey{}).(*model.Token)
	return t
}

// HasScope reports whether the request may use scope: session requests
// (no token) may do everything their user may; token requests need the scope.
func HasScope(ctx context.Context, scope string) bool {
	t := TokenFromContext(ctx)
	return t == nil || t.HasScope(scope)
}

// WithToken stores the authenticating token in ctx (nil leaves ctx as is).
func WithToken(ctx context.Context, t *model.Token) context.Context {
	if t == nil {
		return ctx
	}
	return context.WithValue(ctx, tokenCtxKey{}, t)
}
