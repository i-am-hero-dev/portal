package api

import (
	"context"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/internal/auth/views"
)

// ViewHandler renders templ-based auth views.
type ViewHandler struct {
	svc       auth.AuthService
	providers views.EnabledProviders
	// areaCanon spells a focus area the way projects do (nil = as typed).
	// A func set by the hub keeps the auth domain from importing projects.
	areaCanon func(ctx context.Context, area string) string
	// sessionMgr revokes sessions (nil = revoking is not available).
	sessionMgr SessionManager
	// vaults lists the user's files-proxy machines (nil = panel empty).
	vaults VaultSources
}

// SetAreaCanon sets how a focus area is spelled before it is stored.
func (h *ViewHandler) SetAreaCanon(f func(ctx context.Context, area string) string) {
	h.areaCanon = f
}

// NewViewHandler creates a new view handler.
func NewViewHandler(svc auth.AuthService, providers views.EnabledProviders) *ViewHandler {
	return &ViewHandler{svc: svc, providers: providers}
}

// RegisterRoutes registers public view routes.
func (h *ViewHandler) RegisterRoutes(app fiber.Router) {
	app.Get("/login", h.Login)
	app.Get("/magic-link-sent", h.MagicLinkSent)
}

// RegisterProtectedRoutes registers view routes that require authentication.
func (h *ViewHandler) RegisterProtectedRoutes(router fiber.Router) {
	router.Use(h.ThemeCookie())
	router.Use(h.Focus())
	router.Get("/profile", h.Profile)
	router.Post("/settings/theme", h.SetTheme)
	router.Post("/settings/focus", h.SetFocus)
	router.Delete("/auth/sessions/:id", h.RevokeSession)
	h.registerVaultRoutes(router)
}

// Login renders the login page.
func (h *ViewHandler) Login(c fiber.Ctx) error {
	errorParam := c.Query("error")
	var errorMsg, emailError string
	switch errorParam {
	case "denied":
		errorMsg = "We need access to verify your identity. Please try again."
	case "failed":
		errorMsg = "Authentication failed. Please try again or use a different method."
	case "email":
		emailError = "We cannot send a link to that address. Check the spelling and type it again."
	case "magic_link_disabled":
		errorMsg = "Email sign-in is temporarily unavailable. Please use another sign-in method."
	}
	return renderTempl(c, views.LoginPage(errorMsg, emailError, h.providers))
}

// MagicLinkSent renders the magic link sent page.
func (h *ViewHandler) MagicLinkSent(c fiber.Ctx) error {
	return renderTempl(c, views.MagicLinkSentPage())
}

// Profile renders the profile page.
func (h *ViewHandler) Profile(c fiber.Ctx) error {
	userID := middleware.GetUserIDFromSession(c)
	if userID == "" {
		return c.Redirect().To("/login")
	}

	user, err := h.svc.GetCurrentUser(c.Context(), userID)
	if err != nil {
		return c.Redirect().To("/login")
	}

	linkedProviders := make(map[string]bool)
	for _, ap := range user.AuthProviders {
		linkedProviders[ap.Type] = true
	}

	allProviders := []views.ProviderInfo{
		{Name: "github", Linked: linkedProviders["github"]},
		{Name: "google", Linked: linkedProviders["google"]},
		{Name: "apple", Linked: linkedProviders["apple"]},
		{Name: "email", Linked: linkedProviders["email"]},
	}

	data := views.ProfileData{
		Vaults:             h.vaultsData(c),
		Email:              user.Email,
		DisplayName:        user.DisplayName,
		AvatarURL:          user.AvatarURL,
		Bio:                user.Bio,
		EmailNotifications: user.Preferences.EmailNotifications,
		DigestFrequency:    user.Preferences.DigestFrequency,
		Providers:          allProviders,
		Theme:              user.Preferences.Theme,
	}

	return renderTempl(c, views.ProfilePage(data))
}

// BuildEnabledProviders creates an EnabledProviders struct from a provider registry.
// magicLinkEnabled gates the passwordless magic-link option: it is a kill-switch
// (config AUTH_MAGIC_LINK_ENABLED) used to disable the abused open mail-relay
// endpoint. When false the login form omits the email form entirely.
func BuildEnabledProviders(registry *provider.Registry, magicLinkEnabled bool) views.EnabledProviders {
	return views.EnabledProviders{
		GitHub:    registry.HasProvider("github"),
		Google:    registry.HasProvider("google"),
		Apple:     registry.HasProvider("apple"),
		MagicLink: magicLinkEnabled,
	}
}

func renderTempl(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}
