// Package api — theme.go stores the UI theme on the user profile and
// mirrors it into a "theme" cookie. The cookie is what the page reads
// before first paint (no flash); the profile is what a new device or a
// fresh browser starts from.
package api

import (
	"time"

	"github.com/gofiber/fiber/v3"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// themeCookie is read by the inline script in components.Layout.
const themeCookie = "theme"

// themeCookieTTL: the cookie is only a cache of the profile value.
const themeCookieTTL = 365 * 24 * time.Hour

// SetTheme handles POST /settings/theme (form or JSON field "theme":
// system | light | dark) and answers 204.
func (h *ViewHandler) SetTheme(c fiber.Ctx) error {
	theme := c.FormValue("theme")
	if !model.IsValidTheme(theme) {
		return errx.Validation("theme must be system, light or dark")
	}
	userID := authmw.GetUserIDFromSession(c)
	if userID == "" {
		return errx.Unauthorized("sign in to save the theme")
	}
	if _, err := h.svc.UpdateProfile(c.Context(), userID, model.ProfileUpdate{Theme: &theme}); err != nil {
		return err
	}
	setThemeCookie(c, theme)
	return c.SendStatus(fiber.StatusNoContent)
}

// ThemeCookie fills the theme cookie from the profile when the browser has
// none yet (new device, cleared cookies). One profile read per browser;
// afterwards the cookie short-circuits it.
func (h *ViewHandler) ThemeCookie() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Cookies(themeCookie) != "" || c.Method() != fiber.MethodGet {
			return c.Next()
		}
		userID := authmw.GetUserIDFromSession(c)
		if userID == "" {
			return c.Next()
		}
		u, err := h.svc.GetCurrentUser(c.Context(), userID)
		if err != nil {
			return c.Next() // the page still works on the system theme
		}
		theme := u.Preferences.Theme
		if !model.IsValidTheme(theme) {
			theme = model.ThemeSystem
		}
		// Applies from the next full page load; this one follows the device.
		setThemeCookie(c, theme)
		return c.Next()
	}
}

func setThemeCookie(c fiber.Ctx, theme string) {
	c.Cookie(&fiber.Cookie{
		Name: themeCookie, Value: theme, Path: "/",
		Expires: utc.Now().Add(themeCookieTTL), SameSite: "Lax",
		// Not HttpOnly: the pre-paint script must read it.
	})
}
