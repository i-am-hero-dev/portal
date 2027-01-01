// Package webhook — dispatch.go delivers events to subscriptions.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/signature"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Sign returns the X-Iamhero-Signature value for body.
func Sign(secret string, body []byte) string {
	return signature.Sign([]byte(secret), body)
}

// Dispatch starts one waiter workflow per subscribed delivery.
func (s *Service) Dispatch(ctx context.Context, evt *eventmodel.Event) error {
	if !IsKnownEvent(evt.EventType) || evt.TenantID == "" {
		return nil
	}
	subs, err := s.store.EnabledFor(ctx, evt.TenantID, evt.EventType)
	if err != nil {
		return err
	}
	if len(subs) == 0 {
		return nil
	}
	if s.delivery == nil {
		return errx.Conflict("webhook delivery requires Temporal")
	}
	body, err := json.Marshal(Envelope{ID: evt.EventID, Type: evt.EventType, OccurredAt: evt.Timestamp.UTC().Format(time.RFC3339), Data: s.payloadFor(ctx, evt.TenantID, evt.EventType, evt.Data)})
	if err != nil {
		return fmt.Errorf("encode webhook envelope: %w", err)
	}
	for _, sub := range subs {
		in := DeliveryInput{TenantID: evt.TenantID, SubscriptionID: sub.ID.Hex(), EventType: evt.EventType, DeliveryID: evt.EventID}
		if err := s.queue(ctx, in, body); err != nil {
			return err
		}
	}
	return nil
}

// queue stores the body, then starts the workflow that sends it.
func (s *Service) queue(ctx context.Context, in DeliveryInput, body []byte) error {
	if err := s.store.SaveBody(ctx, in, body); err != nil {
		return err
	}
	if err := s.delivery.StartDelivery(ctx, in); err != nil {
		return fmt.Errorf("queue webhook delivery: %w", err)
	}
	return nil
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
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return errors.New("no answer in time")
	}
	if err != nil {
		return errors.New("could not reach webhook endpoint")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("answered %d", resp.StatusCode)
	}
	return nil
}

// SendTest queues a ping and returns its delivery ID for the settings page.
func (s *Service) SendTest(ctx context.Context, rawID string) (string, error) {
	id, err := bson.ObjectIDFromHex(rawID)
	if err != nil {
		return "", ErrNotFound
	}
	sub, err := s.store.FindSubscription(ctx, id)
	if err != nil {
		return "", err
	}
	if s.delivery == nil {
		return "", errx.Conflict("webhook tests require Temporal")
	}
	if sub.TestKey != "" && !testExpired(sub.TestKey) {
		return sub.TestKey, nil // one runs already: wait for it, do not send another
	}
	key := bson.NewObjectID().Hex()
	body, err := json.Marshal(Envelope{ID: key, Type: "ping", OccurredAt: utc.Now().Format(time.RFC3339), Data: map[string]string{"subscription": sub.Name}})
	if err != nil {
		return "", fmt.Errorf("encode test webhook: %w", err)
	}
	if err := s.store.StartTest(ctx, id, key); err != nil {
		return "", err
	}
	if err := s.queue(ctx, DeliveryInput{TenantID: tenant.MustGet(ctx), SubscriptionID: id.Hex(), EventType: "ping", DeliveryID: key}, body); err != nil {
		// Nothing runs: the next press must be able to send.
		return "", errors.Join(err, s.store.EndTest(ctx, id, key))
	}
	return key, nil
}

// testExpired reports that the test called key can no longer end: its key
// carries the start time, and the workflow has its own time limit.
func testExpired(key string) bool {
	id, err := bson.ObjectIDFromHex(key)
	return err != nil || utc.Now().Sub(id.Timestamp()) > deliveryTimeout
}

// testLostSince reports that the test called key ended without a result and
// that no delivery came after it, so the page still has to say so.
func testLostSince(key string, delivered *time.Time) bool {
	id, err := bson.ObjectIDFromHex(key)
	if err != nil || !testExpired(key) {
		return false
	}
	return delivered == nil || delivered.Before(id.Timestamp().Add(deliveryTimeout))
}

// testStatus returns the result of the test called key, false while it runs.
func (s *Service) testStatus(ctx context.Context, rawID, key string) (DeliveryResult, bool, error) {
	id, err := bson.ObjectIDFromHex(rawID)
	if err != nil {
		return DeliveryResult{}, false, ErrNotFound
	}
	if _, keyErr := bson.ObjectIDFromHex(key); keyErr != nil {
		return DeliveryResult{}, false, ErrNotFound
	}
	if _, subErr := s.store.FindSubscription(ctx, id); subErr != nil {
		return DeliveryResult{}, false, subErr
	}
	if s.testResults.Redis == nil {
		return DeliveryResult{}, false, errx.Conflict("webhook test status is unavailable")
	}
	var result DeliveryResult
	found, err := s.testResults.Load(ctx, deliveryWorkflowID(DeliveryInput{
		TenantID: tenant.MustGet(ctx), SubscriptionID: id.Hex(), DeliveryID: key,
	}), &result)
	return result, found, err
}
