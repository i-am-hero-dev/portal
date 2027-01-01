// Package api provides HTTP handlers for authentication.
// dev_handler.go contains a development-only login endpoint that bypasses OAuth
// for E2E testing. It is only registered when APP_ENV is "development" or "test".
package api

import (
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/logctx"
)

// DevHandler provides a dev-only login endpoint for E2E tests.
// Uses AuthService.FindOrCreateByEmail to resolve users without triggering
// email sends or external provider calls.
type DevHandler struct {
	authSvc auth.AuthService
	log     *zap.Logger
	// sessions writes the session record; nil keeps the bare session.
	sessions SessionStarter
}

// SetSessions sets how sign-ins are recorded (see usersession).
func (h *DevHandler) SetSessions(s SessionStarter) { h.sessions = s }

// NewDevHandler creates a DevHandler. Only call this in dev/test environments.
func NewDevHandler(authSvc auth.AuthService, log *zap.Logger) *DevHandler {
	return &DevHandler{authSvc: authSvc, log: log}
}

// RegisterRoutes registers the dev-login route.
func (h *DevHandler) RegisterRoutes(app fiber.Router) {
	app.Post("/auth/dev-login", h.devLogin)
}

// devLoginRequest is the JSON body for POST /auth/dev-login.
type devLoginRequest struct {
	Email  string `json:"email"`
	UserID string `json:"userID"` // login as existing user by ID (for synced prod data)
}

// devLogin authenticates a user by email or userID without OAuth or magic-link.
// If userID is provided, looks up an existing user by ID.
// If email is provided, finds or creates a user by email.
func (h *DevHandler) devLogin(c fiber.Ctx) error {
	var body devLoginRequest
	if err := c.Bind().JSON(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	if body.Email == "" && body.UserID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "email or userID is required")
	}

	var (
		user *model.User
		err  error
	)

	if body.UserID != "" {
		user, err = h.authSvc.GetCurrentUser(c.Context(), body.UserID)
	} else {
		user, err = h.authSvc.FindOrCreateByEmail(auth.WithSignup(c.Context(), signupFromRequest(c)), body.Email)
	}

	if err != nil {
		logctx.L(c.Context(), h.log).Error("dev-login: user lookup failed", zap.Error(err))
		return fiber.NewError(fiber.StatusInternalServerError, "login failed")
	}

	if err := beginSession(c, h.sessions, user, "dev"); err != nil {
		logctx.L(c.Context(), h.log).Error("dev-login: session creation failed", zap.Error(err))
		return fiber.NewError(fiber.StatusInternalServerError, "session failed")
	}

	logctx.L(c.Context(), h.log).Info("dev-login: user authenticated",
		zap.String("email", user.Email),
		zap.String("userID", user.IDHex()),
	)

	return c.JSON(devLoginResponse{Status: "ok", UserID: user.IDHex()})
}

// devLoginResponse is the JSON response for a successful dev login.
type devLoginResponse struct {
	Status string `json:"status"`
	UserID string `json:"userID"`
}
