// Package webhook — dispatch.go delivers events to subscriptions.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/signature"
	"iamhero.dev/pkg/utc"
)

// Sign returns the X-Iamhero-Signature value for body.
func Sign(secret string, body []byte) string {
	return signature.Sign([]byte(secret), body)
}

// Dispatch delivers one domain event to the tenant's matching
// subscriptions, concurrently. It never returns an error: failures are
// retried here and recorded on the subscription, and returning an error to
// the event router would redeliver to every subscriber.
func (s *Service) Dispatch(ctx context.Context, evt *eventmodel.Event) error {
	if !IsKnownEvent(evt.EventType) || evt.TenantID == "" {
		return nil
	}
	subs, err := s.store.EnabledFor(ctx, evt.TenantID, evt.EventType)
	if err != nil {
		s.log.Error("load webhook subscriptions", zap.Error(err))
		return nil
	}
	if len(subs) == 0 {
		return nil
	}
	body, err := json.Marshal(Envelope{ID: evt.EventID, Type: evt.EventType, OccurredAt: evt.Timestamp.UTC().Format(time.RFC3339), Data: s.payloadFor(ctx, evt.TenantID, evt.EventType, evt.Data)})
	if err != nil {
		s.log.Error("encode webhook envelope", zap.Error(err))
		return nil
	}
	var wg sync.WaitGroup
	for _, sub := range subs {
		wg.Add(1)
		go func(sub *Subscription) {
			defer wg.Done()
			s.deliver(ctx, sub, evt.EventType, evt.EventID, body)
		}(sub)
	}
	wg.Wait()
	return nil
}

// deliver POSTs body with retries and records the outcome.
func (s *Service) deliver(ctx context.Context, sub *Subscription, eventType, deliveryID string, body []byte) {
	secret, err := s.keys.Open(sub.SecretEnc, PurposeWebhookSecret, sub.ID.Hex())
	if err != nil {
		s.record(ctx, sub.ID, "failed: cannot decrypt secret", true)
		return
	}
	var lastErr error
	for attempt := 0; attempt <= len(s.backoff); attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.backoff[attempt-1]):
			}
		}
		if lastErr = s.post(ctx, sub.URL, secret, eventType, deliveryID, body); lastErr == nil {
			s.record(ctx, sub.ID, "delivered "+eventType, false)
			return
		}
	}
	s.log.Warn("webhook delivery failed", zap.String("subscription", sub.ID.Hex()), zap.Error(lastErr))
	s.record(ctx, sub.ID, "failed: "+lastErr.Error(), true)
}

func (s *Service) post(ctx context.Context, url, secret, eventType, deliveryID string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "iamhero-webhooks")
	req.Header.Set("X-Iamhero-Event", eventType)
	req.Header.Set("X-Iamhero-Delivery", deliveryID)
	req.Header.Set("X-Iamhero-Signature", Sign(secret, body))
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("post: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("answered %d", resp.StatusCode)
	}
	return nil
}

func (s *Service) record(ctx context.Context, id bson.ObjectID, status string, failed bool) {
	if len(status) > 300 {
		status = status[:300]
	}
	if err := s.store.RecordDelivery(ctx, id, utc.Now(), status, failed); err != nil {
		s.log.Warn("record webhook delivery", zap.Error(err))
	}
}

// SendTest delivers a ping event to one subscription now and returns the
// outcome, so the user can check the receiver from the settings page.
func (s *Service) SendTest(ctx context.Context, id string) (*Subscription, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}
	sub, err := s.store.FindSubscription(ctx, oid)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(Envelope{ID: bson.NewObjectID().Hex(), Type: "ping", OccurredAt: utc.Now().Format(time.RFC3339), Data: map[string]string{"subscription": sub.Name}})
	if err != nil {
		return nil, errx.Validation("encode ping")
	}
	s.deliver(ctx, sub, "ping", "ping", body)
	return s.store.FindSubscription(ctx, oid)
}
