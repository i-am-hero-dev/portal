package api

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// SetMagicLinkDeliveryAvailable records whether this hub can enqueue email,
// or log the link in development. Verification of issued links stays enabled.
func (h *Handler) SetMagicLinkDeliveryAvailable(available bool) {
	h.magicLinkUnavailable = !available
}

// MagicLinkRequest handles magic link email requests.
func (h *Handler) MagicLinkRequest(c fiber.Ctx) error {
	// Kill-switch: when magic-link sign-in is disabled, never send an email.
	// We redirect to /login without contacting the service, so bots that POST
	// directly to this endpoint (bypassing the hidden form) cannot trigger
	// outbound mail. See SMTPConfig.MagicLinkEnabled for the rationale.
	if !h.magicLinkEnabled {
		return c.Redirect().To("/login?error=magic_link_disabled")
	}

	if h.magicLinkUnavailable {
		return fiber.NewError(fiber.StatusServiceUnavailable, auth.ErrMagicLinkDeliveryUnavailable.Error())
	}

	var body struct {
		Email string `json:"email" form:"email"`
	}
	if err := c.Bind().Body(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request")
	}

	if body.Email == "" {
		return fiber.NewError(fiber.StatusBadRequest, "email is required")
	}

	_, err := h.svc.HandleMagicLinkRequest(auth.WithClientIP(c.Context(), c.IP()), body.Email)
	if errors.Is(err, auth.ErrRateLimited) {
		// Same page as a sent mail: telling a client it hit the limit would
		// also tell it which addresses were asked for recently.
		return c.Redirect().To("/magic-link-sent")
	}
	if errors.Is(err, auth.ErrMagicLinkDeliveryUnavailable) {
		logctx.L(c.Context(), h.log).Warn("magic link queue unavailable", zap.Error(err))
		return fiber.NewError(fiber.StatusServiceUnavailable, auth.ErrMagicLinkDeliveryUnavailable.Error())
	}
	var invalid *errx.Error
	if errors.As(err, &invalid) && invalid.Kind() == errx.KindValidation {
		// Bad input is the person's to correct: back to the form, not a 500.
		return c.Redirect().To("/login?error=email")
	}
	if err != nil {
		logctx.L(c.Context(), h.log).Error("magic link request failed", zap.Error(err))
		return fiber.NewError(fiber.StatusInternalServerError, "failed to send magic link")
	}

	return c.Redirect().To("/magic-link-sent")
}

// MagicLinkVerify (POST from the confirm page) consumes the one-time token and
// signs the person in. The token comes from the form body, never the URL.
func (h *Handler) MagicLinkVerify(c fiber.Ctx) error {
	token := c.FormValue("token")
	if token == "" || !nonceMatches(c) {
		return c.Redirect().To("/login?error=failed")
	}

	user, err := h.svc.HandleMagicLinkVerify(auth.WithSignup(c.Context(), signupFromRequest(c)), token)
	if err != nil {
		logctx.L(c.Context(), h.log).Error("magic link verify failed", zap.Error(err))
		return c.Redirect().To("/login?error=failed")
	}

	if err := beginSession(c, h.sessions, user, "magic"); err != nil {
		logctx.L(c.Context(), h.log).Error("failed to create session", zap.Error(err))
		return c.Redirect().To("/login?error=failed")
	}

	return c.Redirect().To(authmw.AfterLoginPath(c))
}
