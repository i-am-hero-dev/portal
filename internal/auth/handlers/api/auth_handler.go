// Package api provides HTTP handlers for authentication.
package api

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Handler handles auth HTTP requests.
type Handler struct {
	svc      auth.AuthService
	registry *provider.Registry
	log      *zap.Logger

	// magicLinkEnabled is a kill-switch for the passwordless magic-link flow.
	// When false, MagicLinkRequest refuses to send any email. Guards the
	// endpoint against bots that POST directly (bypassing the hidden form),
	// which abused it as an open mail relay to bomb third-party addresses.
	magicLinkEnabled     bool
	magicLinkUnavailable bool

	// sessions writes the session record at sign-in; nil in unit tests.
	sessions SessionStarter
}

// SetSessions sets how sign-ins are recorded (see usersession).
func (h *Handler) SetSessions(s SessionStarter) { h.sessions = s }

// New creates a new auth handler. magicLinkEnabled toggles the magic-link
// sign-in endpoint (config AUTH_MAGIC_LINK_ENABLED).
func New(svc auth.AuthService, registry *provider.Registry, log *zap.Logger, magicLinkEnabled bool) *Handler {
	return &Handler{svc: svc, registry: registry, log: log, magicLinkEnabled: magicLinkEnabled}
}

// RegisterRoutes registers auth routes on the Fiber app.
func (h *Handler) RegisterRoutes(app fiber.Router) {
	authGroup := app.Group("/auth")
	authGroup.Get("/:provider", h.StartOAuth)
	authGroup.Get("/:provider/callback", h.OAuthCallback)
	// Apple uses response_mode=form_post, so its callback arrives as a
	// cross-site POST with code/state in the form body rather than the query.
	authGroup.Post("/:provider/callback", h.OAuthCallback)
	authGroup.Post("/magic-link", h.MagicLinkRequest)
	// GET only shows a confirm page; the token is consumed by the POST.
	authGroup.Get("/magic-link/verify", h.MagicLinkConfirm)
	authGroup.Post("/magic-link/verify", h.MagicLinkVerify)
	authGroup.Post("/logout", h.Logout)
}

// RegisterProtectedRoutes registers auth routes that require authentication.
func (h *Handler) RegisterProtectedRoutes(router fiber.Router) {
	authGroup := router.Group("/auth")
	authGroup.Get("/link/:provider/start", h.LinkStart)
	authGroup.Post("/link/:provider", h.LinkProvider)
	authGroup.Get("/profile", h.Profile)
	authGroup.Put("/profile", h.UpdateProfile)
}

// StartOAuth redirects user to OAuth provider.
func (h *Handler) StartOAuth(c fiber.Ctx) error {
	providerName := c.Params("provider")
	p, ok := h.registry.Get(providerName)
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "unknown provider")
	}

	state, err := h.svc.GenerateOAuthState(c.Context(), providerName)
	if err != nil {
		logctx.L(c.Context(), h.log).Error("failed to generate state", zap.Error(err))
		return fiber.NewError(fiber.StatusInternalServerError, "failed to start auth")
	}

	setOAuthStateCookie(c, providerName, state)
	return c.Redirect().To(p.AuthURL(state))
}

// callbackParam reads an OAuth callback parameter from the query string (GET
// callbacks: GitHub, Google) or, failing that, the form body (POST callbacks:
// Apple's form_post response mode).
func callbackParam(c fiber.Ctx, key string) string {
	if v := c.Query(key); v != "" {
		return v
	}
	return c.FormValue(key)
}

// OAuthCallback handles OAuth provider callback.
func (h *Handler) OAuthCallback(c fiber.Ctx) error {
	providerName := c.Params("provider")
	code := callbackParam(c, "code")
	state := callbackParam(c, "state")

	if code == "" {
		errorParam := callbackParam(c, "error")
		if errorParam == "access_denied" {
			return c.Redirect().To("/login?error=denied")
		}
		return c.Redirect().To("/login?error=failed")
	}

	// The state must belong to this browser (login CSRF) before it is looked up.
	if !takeOAuthStateCookie(c, providerName, state) {
		logctx.L(c.Context(), h.log).Warn("oauth state cookie missing or different", zap.String("provider", providerName))
		return c.Redirect().To("/login?error=failed")
	}

	// Validate state
	expectedProvider, err := h.svc.ValidateOAuthState(c.Context(), state)
	if err != nil || expectedProvider != providerName {
		logctx.L(c.Context(), h.log).Error("invalid oauth state",
			zap.String("provider", providerName),
			zap.Error(err),
		)
		return c.Redirect().To("/login?error=failed")
	}

	user, err := h.svc.HandleOAuthCallback(auth.WithSignup(c.Context(), signupFromRequest(c)), providerName, code, state)
	if err != nil {
		logctx.L(c.Context(), h.log).Error("oauth callback failed",
			zap.String("provider", providerName),
			zap.Error(err),
		)
		return c.Redirect().To("/login?error=failed")
	}

	if err := beginSession(c, h.sessions, user, providerName); err != nil {
		logctx.L(c.Context(), h.log).Error("failed to create session", zap.Error(err))
		return c.Redirect().To("/login?error=failed")
	}

	return c.Redirect().To(authmw.AfterLoginPath(c))
}

// Logout destroys the session and redirects to login.
func (h *Handler) Logout(c fiber.Ctx) error {
	sess := session.FromContext(c)
	if sess != nil {
		if rowID, _ := sess.Get(usersession.SessionKeyRowID).(string); rowID != "" && h.sessions != nil {
			h.sessions.End(c.Context(), authmw.GetUserIDFromSession(c), rowID)
		}
		if err := sess.Destroy(); err != nil {
			logctx.L(c.Context(), h.log).Error("failed to destroy session", zap.Error(err))
		}
	}
	return c.Redirect().To("/login")
}

// linkStateResponse is the body of GET /auth/link/:provider/start.
type linkStateResponse struct {
	State string `json:"state"`
}

// LinkStart begins linking a provider: it returns the single-use state the
// following POST /auth/link/:provider must carry (HERO-325).
func (h *Handler) LinkStart(c fiber.Ctx) error {
	userID := authmw.GetUserIDFromSession(c)
	providerName := c.Params("provider")
	if _, ok := h.registry.Get(providerName); !ok || userID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "unknown provider")
	}
	state, err := h.svc.NewLinkState(c.Context(), userID, providerName)
	if err != nil {
		return err
	}
	return c.JSON(linkStateResponse{State: state})
}

// LinkProvider links an additional auth provider to the current user. The
// request must carry the state LinkStart issued for this user and provider.
func (h *Handler) LinkProvider(c fiber.Ctx) error {
	userID := authmw.GetUserIDFromSession(c)
	if userID == "" {
		return errx.Unauthorized("sign in first")
	}
	providerName := c.Params("provider")
	code := c.Query("code")
	if code == "" {
		return fiber.NewError(fiber.StatusBadRequest, "code is required")
	}
	if err := h.svc.ConsumeLinkState(c.Context(), userID, providerName, c.Query("state")); err != nil {
		return err
	}

	if err := h.svc.LinkProvider(c.Context(), userID, providerName, code); err != nil {
		logctx.L(c.Context(), h.log).Error("link provider failed",
			zap.String("userID", userID),
			zap.String("provider", providerName),
			zap.Error(err),
		)
		return err
	}

	return c.JSON(fiber.Map{"status": "ok"})
}

// Profile returns the current user's profile.
func (h *Handler) Profile(c fiber.Ctx) error {
	userID := session.FromContext(c).Get(authmw.SessionKeyUserID).(string)
	user, err := h.svc.GetCurrentUser(c.Context(), userID)
	if err != nil {
		return err
	}

	return c.JSON(fiber.Map{"data": user})
}
