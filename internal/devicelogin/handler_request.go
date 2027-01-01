package devicelogin

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/skip2/go-qrcode"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/devicelogin/views"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// start (POST /auth/device/start) opens a request for this browser and
// keeps the secret device code in its cookie.
func (h *Handler) start(c fiber.Ctx) error {
	code, _, err := h.Service.Start(c.Context(), c.Get(fiber.HeaderUserAgent), c.IP())
	if errors.Is(err, ErrRateLimited) {
		return rateLimitedErr()
	}
	if err != nil {
		return err
	}
	h.setDeviceCookie(c, code)
	return c.Redirect().Status(fiber.StatusSeeOther).To("/auth/device/wait")
}

// wait (GET /auth/device/wait) shows the QR code and the code to compare.
func (h *Handler) wait(c fiber.Ctx) error {
	r, err := h.Service.ForDevice(c.Context(), c.Cookies(deviceCookie))
	if errors.Is(err, ErrNotFound) {
		return render(c, fiber.StatusOK, views.WaitPage(views.WaitData{Ended: true}))
	}
	if err != nil {
		return err
	}
	return render(c, fiber.StatusOK, views.WaitPage(views.WaitData{UserCode: FormatUserCode(r.UserCode), ExpiresUnix: r.ExpiresAt.Unix()}))
}

// poll (GET /auth/device/poll, every 2 s from the wait page) asks whether
// the request was decided. Only the browser whose cookie holds the device
// code gets an answer; anyone else sees "expired", as for an unknown code.
//
//	pending  -> 204 (htmx keeps polling)
//	approved -> session created, HX-Redirect to the page that asked for the sign-in, else /today
//	denied / expired -> a message fragment that replaces the poller
func (h *Handler) poll(c fiber.Ctx) error {
	out, r, err := h.Service.Poll(c.Context(), c.Cookies(deviceCookie))
	if err != nil {
		return err
	}
	switch out {
	case OutcomePending:
		return c.SendStatus(fiber.StatusNoContent)
	case OutcomeApproved:
		if err := h.signIn(c, r); err != nil {
			logctx.L(c.Context(), h.Log).Error("device sign-in failed", zap.Error(err))
			h.clearDeviceCookie(c)
			return render(c, fiber.StatusOK, views.Ended("Could not finish signing in. Start again.", true))
		}
		h.clearDeviceCookie(c)
		c.Set("HX-Redirect", authmw.AfterLoginPath(c))
		return c.SendStatus(fiber.StatusNoContent)
	case OutcomeDenied:
		h.clearDeviceCookie(c)
		return render(c, fiber.StatusOK, views.Ended("The other device denied this sign-in.", true))
	}
	h.clearDeviceCookie(c)
	return render(c, fiber.StatusOK, views.Ended("This request has expired. Start again.", true))
}

// signIn turns an approved request into a fresh session of the approver,
// with the area limit and length they chose.
func (h *Handler) signIn(c fiber.Ctx, r *Request) error {
	// Second wall behind demomode.Restricted("/approve"): a request approved
	// by the shared demo user (before the block existed, or by a bug) must
	// never become a normal, non-demo session on the demo tenant (HERO-264).
	if r.UserID == demomode.UserID {
		return errx.Forbidden("the shared demo cannot approve a device sign-in")
	}
	u, err := h.Users.GetCurrentUser(c.Context(), r.UserID)
	if err != nil {
		return err
	}
	return h.Sessions.Begin(c, usersession.BeginInput{
		UserID: u.IDHex(), Email: u.Email, DisplayName: u.DisplayName, AvatarURL: u.AvatarURL,
		Method: "device", Areas: r.Areas, Lifetime: lifetime(r),
	})
}

// qr (GET /auth/device/qr) is the QR image for this browser's own request.
// It needs the cookie, so the approval link is not served to anyone else.
func (h *Handler) qr(c fiber.Ctx) error {
	r, err := h.Service.ForDevice(c.Context(), c.Cookies(deviceCookie))
	if err != nil {
		return fiber.ErrNotFound
	}
	png, err := qrcode.Encode(h.BaseURL+"/approve?l="+r.LookupID, qrcode.Medium, 256)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "image/png")
	c.Set("Cache-Control", "no-store")
	return c.Send(png)
}

// cancel (POST /auth/device/cancel) withdraws the request.
func (h *Handler) cancel(c fiber.Ctx) error {
	if err := h.Service.Cancel(c.Context(), c.Cookies(deviceCookie)); err != nil {
		return err
	}
	h.clearDeviceCookie(c)
	return c.Redirect().Status(fiber.StatusSeeOther).To("/login")
}
