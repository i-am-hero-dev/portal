// Package auth provides user authentication and authorization.
// async_email_sender.go implements EmailSender by publishing an event instead of
// calling SMTP synchronously. This decouples the HTTP handler from email delivery
// latency — emails are sent by a background consumer.
package auth

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
)

var _ EmailSender = (*AsyncEmailSender)(nil)

// AsyncEmailSender publishes an email.send.requested event instead of sending
// the email directly. A background event handler picks it up and calls SMTP.
type AsyncEmailSender struct {
	publisher event.Publisher
	log       *zap.Logger
}

// NewAsyncEmailSender creates an AsyncEmailSender backed by the given publisher.
func NewAsyncEmailSender(publisher event.Publisher, log *zap.Logger) *AsyncEmailSender {
	return &AsyncEmailSender{
		publisher: publisher,
		log:       log.Named("async-email"),
	}
}

// Send publishes an email.send.requested event and returns immediately.
// The tenantID is set to "system" because email sending is not tenant-scoped.
func (s *AsyncEmailSender) Send(ctx context.Context, to, subject, body string) error {
	evt, err := eventmodel.NewEvent("email.send.requested", "system", "auth", EmailPayload{
		To:      to,
		Subject: subject,
		Body:    body,
	})
	if err != nil {
		return fmt.Errorf("create email event: %w", err)
	}

	if err := s.publisher.Publish(ctx, evt); err != nil {
		return fmt.Errorf("publish email event: %w", err)
	}

	logctx.L(ctx, s.log).Debug("email event published", zap.String("toHash", EmailHash(to)), zap.String("subject", subject))
	return nil
}
