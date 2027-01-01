// Package webhook — service.go manages subscriptions and inbound hooks.
package webhook

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/safehttp"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// maxPerUser bounds subscriptions and inbound hooks per user.
const maxPerUser = 20

// Service manages webhooks and delivers events.
type Service struct {
	store Store
	// keys seal the signing secrets, bound to field and record (HERO-268).
	keys        *crypto.Keyring
	inbox       *inbox.Service
	http        *http.Client
	log         *zap.Logger
	delivery    DeliveryStarter
	testResults settingscheck.Results
	plan        entitlements.Checker // optional: webhook cap (HERO-260)
	// secretRuns: tasks whose runs got secrets send ids only (HERO-267).
	secretRuns SecretRuns
	// changed is optional, see OnListChange.
	changed func(tenantID string)
}

// OnListChange sets what runs after a webhook of the tenant was added, removed
// or used: the open Webhooks page lists them.
func (s *Service) OnListChange(f func(tenantID string)) { s.changed = f }

func (s *Service) noteChange(ctx context.Context) {
	if s.changed != nil {
		s.changed(tenant.MustGet(ctx))
	}
}

// New creates the service. keys is the ENCRYPTION_KEY keyring.
func New(store Store, keys *crypto.Keyring, in *inbox.Service, log *zap.Logger) (*Service, error) {
	// A nil *Storage in the interface is not == nil, and every call on it would panic.
	mongo, isMongo := store.(*Storage)
	if store == nil || (isMongo && mongo == nil) || in == nil || log == nil {
		return nil, errors.New("webhook: store, inbox and log are required")
	}
	if keys == nil {
		return nil, errors.New("webhook: a valid ENCRYPTION_KEY is required to store signing secrets")
	}
	return &Service{
		store: store, keys: keys, inbox: in, log: log,
		http: safehttp.NewClient(10 * time.Second),
	}, nil
}

// randomToken returns prefix + 32 random bytes, URL-safe.
func randomToken(prefix string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return "", errx.Validation("name must be 1-100 characters")
	}
	return name, nil
}

// CreateSubscription validates and stores a subscription. The signing
// secret is returned once so the receiver can verify signatures.
func (s *Service) CreateSubscription(ctx context.Context, name, url string, events []string) (*Subscription, string, error) {
	name, err := validName(name)
	if err != nil {
		return nil, "", err
	}
	url = strings.TrimSpace(url)
	if urlErr := safehttp.ValidateWebhookURL(url); urlErr != nil {
		return nil, "", errx.Validation("webhook URL must be https on a public host")
	}
	if len(events) == 0 {
		return nil, "", errx.Validation("choose at least one event")
	}
	for _, e := range events {
		if !IsKnownEvent(e) {
			return nil, "", errx.Validation("unknown event: " + e)
		}
	}
	if err = s.checkPlan(ctx); err != nil {
		return nil, "", err
	}
	existing, err := s.store.ListSubscriptions(ctx)
	if err != nil {
		return nil, "", err
	}
	if len(existing) >= maxPerUser {
		return nil, "", errx.Validation(fmt.Sprintf("at most %d webhooks", maxPerUser))
	}
	secret, err := randomToken("whsec_")
	if err != nil {
		return nil, "", err
	}
	// The id is set before the insert: the secret is sealed for this record.
	id := bson.NewObjectID()
	enc, err := s.keys.Seal(secret, PurposeWebhookSecret, id.Hex())
	if err != nil {
		return nil, "", fmt.Errorf("encrypt webhook secret: %w", err)
	}
	sub := &Subscription{
		ID: id, TenantID: tenant.MustGet(ctx), Name: name, URL: url, SecretEnc: enc,
		Events: events, Enabled: true, CreatedAt: utc.Now(),
	}
	if err := s.store.CreateSubscription(ctx, sub); err != nil {
		return nil, "", err
	}
	s.noteChange(ctx)
	return sub, secret, nil
}

// ListSubscriptions lists the user's subscriptions.
func (s *Service) ListSubscriptions(ctx context.Context) ([]*Subscription, error) {
	return s.store.ListSubscriptions(ctx)
}

// DeleteSubscription removes a subscription.
func (s *Service) DeleteSubscription(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}
	if err := s.store.DeleteSubscription(ctx, oid); err != nil {
		return err
	}
	s.noteChange(ctx)
	return nil
}

// CreateHook creates an inbound hook; the token (part of the URL) and the
// signing secret are returned once and never shown again.
func (s *Service) CreateHook(ctx context.Context, name string) (hook *InboundHook, token, secret string, err error) {
	name, err = validName(name)
	if err != nil {
		return nil, "", "", err
	}
	if err = s.checkPlan(ctx); err != nil {
		return nil, "", "", err
	}
	existing, err := s.store.ListHooks(ctx)
	if err != nil {
		return nil, "", "", err
	}
	if len(existing) >= maxPerUser {
		return nil, "", "", errx.Validation(fmt.Sprintf("at most %d inbound hooks", maxPerUser))
	}
	if token, err = randomToken("ihk_"); err != nil {
		return nil, "", "", err
	}
	if secret, err = randomToken("whsec_"); err != nil {
		return nil, "", "", err
	}
	id := bson.NewObjectID()
	enc, err := s.keys.Seal(secret, PurposeInboundSecret, id.Hex())
	if err != nil {
		return nil, "", "", fmt.Errorf("encrypt inbound hook secret: %w", err)
	}
	hook = &InboundHook{
		ID: id, TenantID: tenant.MustGet(ctx), Name: name, TokenHash: hashToken(token),
		SecretEnc: enc, CreatedAt: utc.Now(),
	}
	if err := s.store.CreateHook(ctx, hook); err != nil {
		return nil, "", "", err
	}
	s.noteChange(ctx)
	return hook, token, secret, nil
}

// ListHooks lists the user's inbound hooks.
func (s *Service) ListHooks(ctx context.Context) ([]*InboundHook, error) {
	return s.store.ListHooks(ctx)
}

// DeleteHook removes an inbound hook (its URL stops working).
func (s *Service) DeleteHook(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}
	if err := s.store.DeleteHook(ctx, oid); err != nil {
		return err
	}
	s.noteChange(ctx)
	return nil
}

// SetDeliveryStarter wires outbound requests to the waiter.
func (s *Service) SetDeliveryStarter(starter DeliveryStarter) { s.delivery = starter }

func (s *Service) WithTestResults(results settingscheck.Results) { s.testResults = results }
