package webhook

import (
	"context"
	"net/http"

	"iamhero.dev/internal/event"
)

// The private members the tests of package webhook_test drive; its mocks import this package.

const (
	DeliveryAttempt = deliveryAttempt
	DeliveryOutcome = deliveryOutcome
	DeliveryTimeout = deliveryTimeout
	RedactedNote    = redactedNote
	TestLost        = testLost
	WebhookGone     = webhookGone
)

var (
	ErrNoBody   = errNoBody
	HashToken   = hashToken
	RunDelivery = runDelivery
)

// SetHTTPClient replaces the safe client, which refuses 127.0.0.1.
func (s *Service) SetHTTPClient(c *http.Client) { s.http = c }

func (s *Service) RegisterOn(w deliveryRegistry, pub event.Publisher) { s.registerDelivery(w, pub) }

func (s *Service) AttemptDelivery(ctx context.Context, in DeliveryInput) error {
	return s.attemptDelivery(ctx, in)
}

func (s *Service) FinishDelivery(ctx context.Context, pub event.Publisher, in DeliveryInput, r DeliveryResult) error {
	return s.finishDelivery(ctx, pub, in, r)
}

func (s *Service) TestStatus(ctx context.Context, rawID, key string) (DeliveryResult, bool, error) {
	return s.testStatus(ctx, rawID, key)
}
