// Package api provides billing JSON API handlers.
package api

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/tenant"
)

// Handler handles billing API requests.
type Handler struct {
	svc billing.Service
	log *zap.Logger
}

// New creates a new billing API handler.
func New(svc billing.Service, log *zap.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// RegisterRoutes registers billing API routes on a protected group.
//
// There is deliberately no route that changes the tier: PUT
// /api/billing/subscription/tier let any signed-in user raise their own plan
// for free, and nothing in the product calls it (HERO-264). A plan change
// belongs behind a payment provider or an admin tool, not a user endpoint.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/billing/subscription", h.getSubscription)
}

// SubscriptionResponse is the JSON response for a subscription.
type SubscriptionResponse struct {
	ID           string           `json:"id,omitempty"`
	Tier         model.Tier       `json:"tier"`
	PreviousTier model.Tier       `json:"previousTier,omitempty"`
	Limits       model.TierLimits `json:"limits"`
	ChangedAt    string           `json:"changedAt,omitempty"`
	CreatedAt    string           `json:"createdAt,omitempty"`
}

func toResponse(sub *model.Subscription) SubscriptionResponse {
	return SubscriptionResponse{
		ID:           sub.ID.Hex(),
		Tier:         sub.Tier,
		PreviousTier: sub.PreviousTier,
		Limits:       sub.Tier.Limits(),
		ChangedAt:    sub.ChangedAt.Format(time.RFC3339),
		CreatedAt:    sub.CreatedAt.Format(time.RFC3339),
	}
}

func (h *Handler) getSubscription(c fiber.Ctx) error {
	sub, err := h.svc.GetSubscription(c.Context())
	if err != nil {
		return err
	}
	if sub.TenantID != tenant.Get(c.Context()) {
		// A shared tenant is on its owner's plan. The members need its limits,
		// not the owner's record.
		return c.JSON(fiber.Map{"data": SubscriptionResponse{Tier: sub.Tier, Limits: sub.Tier.Limits()}})
	}
	return c.JSON(fiber.Map{"data": toResponse(sub)})
}
