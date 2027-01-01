// Package api_test contains integration-style tests for the auth API handler.
// Tests use Fiber's app.Test() to send HTTP requests against a real Fiber app
// with an in-memory session store, exercising the full handler stack without
// a real database or OAuth provider.
package api_test

import (
	"context"
	"errors"
	"testing"

	"github.com/gofiber/fiber/v3"
	fibersession "github.com/gofiber/fiber/v3/middleware/session"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/handlers/api"
	"iamhero.dev/internal/auth/middleware"
	authmocks "iamhero.dev/internal/auth/mocks"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/internal/auth/views"
)

// ----------------------------------------------------------------------------
// Mock OAuth provider
// ----------------------------------------------------------------------------

// mockOAuthProvider is a minimal OAuth provider used to populate the registry
// without requiring real credentials or network access.
type mockOAuthProvider struct {
	name    string
	authURL string
}

func (m *mockOAuthProvider) Name() string { return m.name }

func (m *mockOAuthProvider) AuthURL(state string) string { return m.authURL + "?state=" + state }

func (m *mockOAuthProvider) Exchange(_ context.Context, _ string) (*auth.ProviderUserInfo, *auth.ProviderTokenPair, error) {
	return nil, nil, nil
}

// Compile-time assertion: mockOAuthProvider must satisfy auth.Provider.
var _ auth.Provider = (*mockOAuthProvider)(nil)

// ----------------------------------------------------------------------------
// Test app helpers
// ----------------------------------------------------------------------------

// testErrorHandler returns a Fiber error handler that writes the status code
// from the error (Fiber's default behavior, replicated here for transparency).
func testErrorHandler() fiber.ErrorHandler {
	return func(c fiber.Ctx, err error) error {
		code := fiber.StatusInternalServerError
		var e *fiber.Error
		if errors.As(err, &e) {
			code = e.Code
		}
		return c.Status(code).SendString(err.Error())
	}
}

// newTestAppWithSession creates a Fiber app with an in-memory session store and
// registers the auth handler routes. The session middleware is necessary because
// several handlers (OAuthCallback success, MagicLinkVerify success) call
// session.FromContext(c) to persist the authenticated user's ID.
func newTestAppWithSession(svc auth.AuthService, registry *provider.Registry) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})

	// Use the in-memory session store so tests are hermetic and require no Redis.
	handler, _ := fibersession.NewWithStore()
	app.Use(handler)

	h := api.New(svc, registry, zap.NewNop(), true)
	h.RegisterRoutes(app)
	return app
}

// newTestApp creates a Fiber app without a session middleware for tests that
// do not exercise session-dependent paths.
func newTestApp(svc auth.AuthService, registry *provider.Registry) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	h := api.New(svc, registry, zap.NewNop(), true)
	h.RegisterRoutes(app)
	return app
}

// githubProvider returns a mock GitHub OAuth provider pointing at a fake URL.
func githubProvider() *mockOAuthProvider {
	return &mockOAuthProvider{
		name:    "github",
		authURL: "https://github.com/login/oauth/authorize",
	}
}

// newGithubRegistry builds a provider.Registry that contains a single mock
// GitHub provider, matching the route parameter :provider used in tests.
func newGithubRegistry() *provider.Registry {
	return provider.NewMockRegistry("github", githubProvider())
}

// newTestAppWithProtectedRoutes creates a Fiber app with session middleware that
// pre-populates the session with a user ID, then registers the protected routes.
// This mimics the behavior of an authenticated user hitting protected endpoints.
func newTestAppWithProtectedRoutes(svc auth.AuthService, registry *provider.Registry, userID string) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})

	handler, store := fibersession.NewWithStore()
	app.Use(handler)

	// Middleware that pre-sets the userID in the session to simulate an
	// authenticated user. This is necessary because LinkProvider and Profile
	// read session.FromContext(c).Get(middleware.SessionKeyUserID).
	app.Use(func(c fiber.Ctx) error {
		sess := fibersession.FromContext(c)
		if sess != nil {
			sess.Set(middleware.SessionKeyUserID, userID)
		}
		return c.Next()
	})
	_ = store // keep store reference alive

	h := api.New(svc, registry, zap.NewNop(), true)
	h.RegisterProtectedRoutes(app)
	return app
}

// newViewTestApp creates a Fiber app with the view handler routes registered.
func newViewTestApp(svc auth.AuthService) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	vh := api.NewViewHandler(svc, views.EnabledProviders{GitHub: true, Google: true, Apple: true, MagicLink: true})
	vh.RegisterRoutes(app)
	return app
}

// newViewTestAppWithSession creates a Fiber app with session middleware and
// protected view routes, pre-setting a user ID in the session.
func newViewTestAppWithSession(svc auth.AuthService, userID string) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	handler, _ := fibersession.NewWithStore()
	app.Use(handler)
	if userID != "" {
		app.Use(func(c fiber.Ctx) error {
			sess := fibersession.FromContext(c)
			if sess != nil {
				sess.Set(middleware.SessionKeyUserID, userID)
			}
			return c.Next()
		})
	}
	vh := api.NewViewHandler(svc, views.EnabledProviders{GitHub: true, Google: true, Apple: true, MagicLink: true})
	vh.RegisterProtectedRoutes(app)
	return app
}

// newMockAuthService creates a new mockery-generated AuthService mock.
func newMockAuthService(t *testing.T) *authmocks.AuthService {
	t.Helper()
	return authmocks.NewAuthService(t)
}
