package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/views"
	"iamhero.dev/pkg/logctx"
)

// magicNonceCookie ties the confirm POST to the browser that opened the link
// (double submit). Without it any site could auto-submit a form with an
// attacker's own token and sign the victim in to the attacker's account.
const magicNonceCookie = "magic_nonce"

// MagicLinkConfirm (GET) shows the confirm page. It deliberately does not use
// the token: mail scanners and link previews fetch GET links, and the
// one-time token must survive until a person presses the button.
func (h *Handler) MagicLinkConfirm(c fiber.Ctx) error {
	token := c.Query("token")
	if token == "" {
		return c.Redirect().To("/login?error=failed")
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		logctx.L(c.Context(), h.log).Error("magic link nonce", zap.Error(err))
		return fiber.NewError(fiber.StatusInternalServerError, "failed to start sign-in")
	}
	nonce := hex.EncodeToString(raw)
	c.Cookie(&fiber.Cookie{
		Name: magicNonceCookie, Value: nonce, Path: "/auth/magic-link", HTTPOnly: true,
		SameSite: "Strict", Secure: authmw.SecureCookies(), MaxAge: 15 * 60,
	})
	// The URL holds a credential: never cache the page, never send it as Referer.
	c.Set("Cache-Control", "no-store")
	c.Set("Referrer-Policy", "no-referrer")
	return renderTempl(c, views.MagicLinkConfirmPage(views.MagicLinkConfirmData{Token: token, Nonce: nonce}))
}

// nonceMatches checks the form nonce against the cookie in constant time.
func nonceMatches(c fiber.Ctx) bool {
	cookie := c.Cookies(magicNonceCookie)
	form := c.FormValue("nonce")
	return cookie != "" && subtle.ConstantTimeCompare([]byte(cookie), []byte(form)) == 1
}
