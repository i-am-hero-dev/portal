// Package api — focus.go stores the focused area (OmniFocus "focus") on the
// profile and mirrors it into a cookie, the same way as the theme: the
// cookie avoids a profile read on every request, the profile carries the
// choice to a new device.
package api

import (
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// focusCookie holds the url-escaped focused area; focusAll means "all
// areas" (an empty cookie would look like "not loaded from the profile").
const (
	focusCookie = "focus"
	focusAll    = "-"
)

// SetFocus handles POST /settings/focus (form field "area", "" = all). The
// page reloads (HX-Refresh) because every view on it depends on the focus.
func (h *ViewHandler) SetFocus(c fiber.Ctx) error {
	area := strings.TrimSpace(c.FormValue("area"))
	if h.areaCanon != nil {
		// Store the spelling projects use, so the focus matches them exactly.
		area = h.areaCanon(c.Context(), area)
	}
	userID := authmw.GetUserIDFromSession(c)
	if userID == "" {
		return errx.Unauthorized("sign in to change the focus")
	}
	if sc := areascope.From(c.Context()); sc != nil {
		// An area-limited sign-in (approved from another device) may focus
		// only inside its areas, and keeps the choice in its own cookie:
		// writing the profile would move the owner's focus on every device.
		if area != "" && !areascope.Contains(sc.Areas, area) {
			return errx.Forbidden("this sign-in is limited to " + strings.Join(sc.Areas, ", "))
		}
		setFocusCookie(c, area)
		c.Set("HX-Refresh", "true")
		return c.SendStatus(fiber.StatusNoContent)
	}
	if _, err := h.svc.UpdateProfile(c.Context(), userID, model.ProfileUpdate{FocusArea: &area}); err != nil {
		return err
	}
	setFocusCookie(c, area)
	c.Set("HX-Refresh", "true")
	return c.SendStatus(fiber.StatusNoContent)
}

// Focus puts the focused area into the request context (areascope.Focus).
// Without a cookie it loads the choice from the profile once and sets it.
func (h *ViewHandler) Focus() fiber.Handler {
	return func(c fiber.Ctx) error {
		raw := c.Cookies(focusCookie)
		scope := areascope.From(c.Context())
		if raw == "" && scope == nil {
			raw = focusAll
			if userID := authmw.GetUserIDFromSession(c); userID != "" {
				if u, err := h.svc.GetCurrentUser(c.Context(), userID); err == nil {
					setFocusCookie(c, u.Preferences.FocusArea)
					raw = url.QueryEscape(u.Preferences.FocusArea)
				}
			}
		}
		if raw != "" && raw != focusAll {
			// A limited sign-in ignores a focus outside its areas (a cookie
			// copied from another session): the views would show nothing.
			if area, err := url.QueryUnescape(raw); err == nil && (scope == nil || areascope.Contains(scope.Areas, area)) {
				// A copy: contexts made from this one outlive the request, and the
				// cookie's text sits in a buffer the next request overwrites.
				c.SetContext(areascope.WithFocus(c.Context(), strings.Clone(area)))
			}
		}
		return c.Next()
	}
}

func setFocusCookie(c fiber.Ctx, area string) {
	v := focusAll
	if area != "" {
		v = url.QueryEscape(area)
	}
	c.Cookie(&fiber.Cookie{
		Name: focusCookie, Value: v, Path: "/", HTTPOnly: true,
		Expires: utc.Now().Add(themeCookieTTL), SameSite: "Lax",
	})
}
