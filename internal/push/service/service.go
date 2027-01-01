// Package service holds the push use cases: manage a user's devices, send a
// test, and announce "an agent is waiting for you".
package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/safehttp"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Field limits. The endpoint cap is generous (FCM endpoints are ~200 bytes,
// Apple's ~150) and only stops abuse of the collection.
const (
	maxEndpointLen  = 2048
	maxUserAgentLen = 200
	p256dhBytes     = 65 // uncompressed P-256 point
	authBytes       = 16
)

// Service manages push subscriptions and sends notifications. A nil sender
// means the feature is off (no VAPID keys configured): Enabled reports it and
// every sending method answers push.ErrDisabled.
type Service struct {
	store     push.Storage
	sender    push.Sender
	publicKey string
	log       *zap.Logger
	plan      entitlements.Checker // optional: push is a plan feature (HERO-260)
}

// New creates the service. sender and publicKey are both empty when push is
// not configured.
func New(store push.Storage, sender push.Sender, publicKey string, log *zap.Logger) *Service {
	return &Service{store: store, sender: sender, publicKey: publicKey, log: log.Named("push")}
}

// Enabled reports whether VAPID keys are configured.
func (s *Service) Enabled() bool { return s.sender != nil }

// PublicKey is the VAPID public key the browser subscribes with.
func (s *Service) PublicKey() string { return s.publicKey }

// SubscribeInput is what a browser's PushSubscription.toJSON() gives.
type SubscribeInput struct {
	Endpoint  string
	P256dh    string
	Auth      string
	UserAgent string
}

// Subscribe stores (or refreshes) a device of userID. The context carries the
// tenant. The endpoint must be https on a public host, because the waiter will
// POST to it: an unchecked endpoint would be an SSRF primitive.
func (s *Service) Subscribe(ctx context.Context, userID string, in SubscribeInput) (*model.Subscription, error) {
	if !s.Enabled() {
		return nil, push.ErrDisabled
	}
	if err := s.checkPlan(ctx); err != nil {
		return nil, err
	}
	if err := validate(in); err != nil {
		return nil, err
	}
	existing, err := s.store.ListByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	known := false
	for _, d := range existing {
		known = known || d.Endpoint == in.Endpoint
	}
	if !known && len(existing) >= push.MaxDevices {
		return nil, push.ErrTooManyDevices
	}
	sub := &model.Subscription{
		TenantID: tenant.Get(ctx), UserID: userID, Endpoint: in.Endpoint,
		P256dh: strings.TrimRight(in.P256dh, "="), Auth: strings.TrimRight(in.Auth, "="),
		UserAgent: truncate(in.UserAgent, maxUserAgentLen), CreatedAt: utc.Now(),
	}
	if err := s.store.Upsert(ctx, sub); err != nil {
		return nil, err
	}
	return sub, nil
}

// validate checks the browser-supplied subscription.
func validate(in SubscribeInput) error {
	if len(in.Endpoint) > maxEndpointLen || safehttp.ValidateWebhookURL(in.Endpoint) != nil {
		return push.ErrBadSubscription
	}
	if !keyOK(in.P256dh, p256dhBytes) || !keyOK(in.Auth, authBytes) {
		return push.ErrBadSubscription
	}
	return nil
}

// keyOK reports whether k is base64url of exactly n bytes.
func keyOK(k string, n int) bool {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(k, "="))
	return err == nil && len(b) == n
}

// Unsubscribe removes the user's device by endpoint (this browser turned push off).
func (s *Service) Unsubscribe(ctx context.Context, userID, endpoint string) error {
	if endpoint == "" || len(endpoint) > maxEndpointLen {
		return errx.Validation("endpoint is required")
	}
	return s.store.DeleteByEndpoint(ctx, userID, endpoint)
}

// Remove deletes one of the user's devices by id (the settings list).
func (s *Service) Remove(ctx context.Context, userID, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return push.ErrNotFound
	}
	return s.store.DeleteByID(ctx, userID, oid)
}

// Devices lists the user's devices.
func (s *Service) Devices(ctx context.Context, userID string) ([]*model.Subscription, error) {
	return s.store.ListByUser(ctx, userID)
}

// truncate cuts s to n runes, adding an ellipsis when it cut.
func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}
