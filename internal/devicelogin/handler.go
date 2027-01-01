package devicelogin

import (
	"context"
	"errors"
	"time"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/utc"
)

// UserReader loads the user an approval was made for (auth.AuthService).
type UserReader interface {
	GetCurrentUser(ctx context.Context, userID string) (*model.User, error)
}

// AreaLister lists the project areas that exist (project.Service).
type AreaLister interface {
	Areas(ctx context.Context) ([]string, error)
}

// SessionStarter signs a browser in (usersession.Service).
type SessionStarter interface {
	Begin(c fiber.Ctx, in usersession.BeginInput) error
}

// deviceCookie holds the secret device code on the new browser. Strict
// SameSite and a path of its own: it is sent only to the poll and QR
// endpoints of this site, never with a cross-site request.
const deviceCookie = "device_code"

// HandlerConfig holds what the handler needs; Validate checks it.
type HandlerConfig struct {
	Service  *Service
	Users    UserReader
	Areas    AreaLister
	Sessions SessionStarter
	Log      *zap.Logger
	// BaseURL is the public address put in the QR code (APP_BASE_URL).
	BaseURL string
	// SecureCookie sets the Secure flag on the device cookie (production).
	SecureCookie bool
}

// Validate reports a missing dependency.
func (c HandlerConfig) Validate() error {
	switch {
	case c.Service == nil:
		return errors.New("devicelogin: Service is required")
	case c.Users == nil:
		return errors.New("devicelogin: Users is required")
	case c.Areas == nil:
		return errors.New("devicelogin: Areas is required")
	case c.Sessions == nil:
		return errors.New("devicelogin: Sessions is required")
	case c.Log == nil:
		return errors.New("devicelogin: Log is required")
	case c.BaseURL == "":
		return errors.New("devicelogin: BaseURL is required")
	}
	return nil
}

// Handler serves both halves of the flow: the new browser's pages
// (handler_request.go) and the approval pages (handler_approve.go).
type Handler struct {
	HandlerConfig
}

// NewHandler validates cfg and creates the handler.
func NewHandler(cfg HandlerConfig) (*Handler, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Handler{HandlerConfig: cfg}, nil
}

// RegisterPublicRoutes registers what a signed-out browser uses, and the
// "remember where to return" step in front of /approve.
func (h *Handler) RegisterPublicRoutes(app fiber.Router) {
	app.Post("/auth/device/start", h.start)
	app.Get("/auth/device/wait", h.wait)
	app.Get("/auth/device/poll", h.poll)
	app.Get("/auth/device/qr", h.qr)
	app.Post("/auth/device/cancel", h.cancel)
	app.Get("/approve", h.rememberApprove)
}

// RegisterProtectedRoutes registers the approval pages (signed in only).
func (h *Handler) RegisterProtectedRoutes(r fiber.Router) {
	r.Get("/approve", h.approvePage)
	r.Post("/approve/code", h.enterCode)
	r.Post("/approve", h.decide)
}

func render(c fiber.Ctx, status int, component templ.Component) error {
	c.Status(status)
	c.Set("Content-Type", "text/html; charset=utf-8")
	c.Set("Cache-Control", "no-store")
	return component.Render(c.Context(), c)
}

func (h *Handler) setDeviceCookie(c fiber.Ctx, code string) {
	c.Cookie(&fiber.Cookie{
		Name: deviceCookie, Value: code, Path: "/auth/device", HTTPOnly: true,
		SameSite: "Strict", Secure: h.SecureCookie, Expires: utc.Now().Add(RequestTTL + time.Minute),
	})
}

func (h *Handler) clearDeviceCookie(c fiber.Ctx) {
	c.Cookie(&fiber.Cookie{
		Name: deviceCookie, Value: "", Path: "/auth/device", HTTPOnly: true,
		SameSite: "Strict", Secure: h.SecureCookie, MaxAge: -1,
	})
}

// rateLimitedErr is the 429 the hub error handler shows.
func rateLimitedErr() error {
	return fiber.NewError(fiber.StatusTooManyRequests, "too many attempts, wait a few minutes and try again")
}
