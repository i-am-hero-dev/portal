// Package view provides billing Templ page rendering handlers.
package view

import (
	"context"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/views"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/logctx"
)

// UsageReader gives the plan and usage for the "Plan & limits" panel
// (HERO-260); *entitlements.Service implements it.
type UsageReader interface {
	Usage(ctx context.Context) (*entitlements.Usage, error)
}

// Option customises the handler.
type Option func(*Handler)

// WithUsage shows the "Plan & limits" panel. Without it the page is as before.
func WithUsage(u UsageReader) Option { return func(h *Handler) { h.usage = u } }

// Handler renders billing Templ pages.
type Handler struct {
	svc   billing.Service
	log   *zap.Logger
	usage UsageReader
}

// New creates a new billing view handler.
func New(svc billing.Service, log *zap.Logger, opts ...Option) *Handler {
	h := &Handler{svc: svc, log: log}
	for _, o := range opts {
		o(h)
	}
	return h
}

// RegisterRoutes registers billing view routes on a protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/billing", h.subscription)
}

func renderTempl(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}

func (h *Handler) subscription(c fiber.Ctx) error {
	sub, err := h.svc.GetSubscription(c.Context())
	if err != nil {
		return err
	}

	projectCount, err := h.svc.CountProjects(c.Context())
	if err != nil {
		return err
	}

	limits := sub.Tier.Limits()

	data := views.SubscriptionPageData{Subscription: sub, Limits: limits, ProjectCount: projectCount}
	if h.usage != nil {
		// The panel is information only: if reading it fails the page still
		// shows the plan, without the panel.
		if u, uerr := h.usage.Usage(c.Context()); uerr != nil {
			logctx.L(c.Context(), h.log).Warn("plan usage unavailable", zap.Error(uerr))
		} else {
			data.Usage = u
		}
	}
	return renderTempl(c, views.SubscriptionPage(data))
}
