// Package handlers serves the push endpoints and the settings panel.
package handlers

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/push/model"
	"iamhero.dev/internal/push/service"
	"iamhero.dev/internal/push/views"
	"iamhero.dev/pkg/errx"
)

// Service is what the handler needs from the push service.
type Service interface {
	Enabled() bool
	PublicKey() string
	Subscribe(ctx context.Context, userID string, in service.SubscribeInput) (*model.Subscription, error)
	Unsubscribe(ctx context.Context, userID, endpoint string) error
	Remove(ctx context.Context, userID, id string) error
	Devices(ctx context.Context, userID string) ([]*model.Subscription, error)
	SendTest(ctx context.Context, userID string) (service.Result, error)
}

// Handler serves /push/*. All routes sit behind authentication.
type Handler struct {
	svc    Service
	userID func(fiber.Ctx) string
}

// New creates the handler. userID reads the signed-in user from the request
// (authmw.GetUserIDFromSession in the hub); it is a parameter so tests need no session store.
func New(svc Service, userID func(fiber.Ctx) string) *Handler {
	return &Handler{svc: svc, userID: userID}
}

// RegisterRoutes registers the routes on the protected group.
//
// CSRF: the session cookie is SameSite=Lax, so a cross-site POST/DELETE
// arrives without it. As a second layer the JSON routes accept only
// application/json (a cross-site form cannot send it without a CORS
// preflight) and the htmx route needs the HX-Request header (same reason).
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/push/panel", h.panel)
	r.Post("/push/subscriptions", h.subscribe)
	r.Delete("/push/subscriptions", h.unsubscribe)
	r.Delete("/push/subscriptions/:id", h.remove)
	r.Post("/push/test", h.test)
}

// SubscribeRequest is PushSubscription.toJSON() as the browser makes it.
type SubscribeRequest struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// SubscribeResponse answers a subscribe.
type SubscribeResponse struct {
	ID string `json:"id"`
}

// UnsubscribeRequest names the device to drop by its endpoint.
type UnsubscribeRequest struct {
	Endpoint string `json:"endpoint"`
}

// TestResponse says how many devices took the test push.
type TestResponse struct {
	Sent   int `json:"sent"`
	Gone   int `json:"gone"`
	Failed int `json:"failed"`
}

// user returns the signed-in user or an Unauthorized error.
func (h *Handler) user(c fiber.Ctx) (string, error) {
	id := h.userID(c)
	if id == "" {
		return "", errx.Unauthorized("sign in to manage push notifications")
	}
	return id, nil
}

// requireJSON rejects a mutating request that is not application/json.
func requireJSON(c fiber.Ctx) error {
	if !strings.HasPrefix(strings.ToLower(c.Get(fiber.HeaderContentType)), fiber.MIMEApplicationJSON) {
		return fiber.NewError(fiber.StatusUnsupportedMediaType, "send application/json")
	}
	return nil
}

func (h *Handler) panel(c fiber.Ctx) error {
	uid, err := h.user(c)
	if err != nil {
		return err
	}
	return h.renderPanel(c, uid)
}

func (h *Handler) renderPanel(c fiber.Ctx, uid string) error {
	data := views.PanelData{Enabled: h.svc.Enabled(), PublicKey: h.svc.PublicKey()}
	if data.Enabled {
		subs, err := h.svc.Devices(c.Context(), uid)
		if err != nil {
			return err
		}
		data.Devices = views.Rows(subs)
	}
	c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
	c.Set(fiber.HeaderCacheControl, "no-store")
	return views.Panel(data).Render(c.Context(), c)
}

func (h *Handler) subscribe(c fiber.Ctx) error {
	uid, err := h.user(c)
	if err != nil {
		return err
	}
	if jerr := requireJSON(c); jerr != nil {
		return jerr
	}
	var req SubscribeRequest
	if berr := c.Bind().JSON(&req); berr != nil {
		return errx.Validation("invalid request body")
	}
	sub, err := h.svc.Subscribe(c.Context(), uid, service.SubscribeInput{
		Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth, UserAgent: c.Get(fiber.HeaderUserAgent),
	})
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(SubscribeResponse{ID: sub.ID.Hex()})
}

func (h *Handler) unsubscribe(c fiber.Ctx) error {
	uid, err := h.user(c)
	if err != nil {
		return err
	}
	if jerr := requireJSON(c); jerr != nil {
		return jerr
	}
	var req UnsubscribeRequest
	if berr := c.Bind().JSON(&req); berr != nil {
		return errx.Validation("invalid request body")
	}
	if err := h.svc.Unsubscribe(c.Context(), uid, req.Endpoint); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// remove deletes one device from the settings list and answers with the
// refreshed panel (htmx swaps it in).
func (h *Handler) remove(c fiber.Ctx) error {
	uid, err := h.user(c)
	if err != nil {
		return err
	}
	if c.Get("HX-Request") != "true" {
		return fiber.NewError(fiber.StatusBadRequest, "htmx request expected")
	}
	if err := h.svc.Remove(c.Context(), uid, c.Params("id")); err != nil && !isNotFound(err) {
		return err // an already removed device is fine: the panel just refreshes
	}
	return h.renderPanel(c, uid)
}

func (h *Handler) test(c fiber.Ctx) error {
	uid, err := h.user(c)
	if err != nil {
		return err
	}
	if jerr := requireJSON(c); jerr != nil {
		return jerr
	}
	res, err := h.svc.SendTest(c.Context(), uid)
	if err != nil {
		return err
	}
	return c.JSON(TestResponse{Sent: res.Sent, Gone: res.Gone, Failed: res.Failed})
}

func isNotFound(err error) bool { return errx.HTTPStatus(err) == fiber.StatusNotFound }
