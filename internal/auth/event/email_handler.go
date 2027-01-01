// Package event provides event handlers for the auth domain.
// email_handler.go consumes email.send.requested events and delivers
// the email via SMTP. This runs in a background goroutine managed by
// the event router, decoupling HTTP handlers from email delivery latency.
package event

import (
	"context"
	"encoding/json"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
)

// EmailHandler consumes email.send.requested events and sends them via SMTP.
type EmailHandler struct {
	sender auth.EmailSender
	log    *zap.Logger
}

// EmailHandlerConfig holds required dependencies for the EmailHandler.
type EmailHandlerConfig struct {
	Sender auth.EmailSender
	Logger *zap.Logger
}

// Validate checks that all required dependencies are present.
func (c EmailHandlerConfig) Validate() error {
	if c.Sender == nil {
		return fmt.Errorf("sender is required")
	}
	if c.Logger == nil {
		return fmt.Errorf("logger is required")
	}
	return nil
}

// NewEmailHandler creates an EmailHandler that delivers emails via the given sender.
func NewEmailHandler(cfg EmailHandlerConfig) (*EmailHandler, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid email handler config: %w", err)
	}
	return &EmailHandler{
		sender: cfg.Sender,
		log:    cfg.Logger.Named("email-handler"),
	}, nil
}

// HandleSendRequested processes an email.send.requested event.
// On failure it logs the error and returns nil to ack the message,
// preventing infinite retry loops for permanently undeliverable emails.
func (h *EmailHandler) HandleSendRequested(ctx context.Context, evt *eventmodel.Event) error {
	var payload auth.EmailPayload
	if err := json.Unmarshal(evt.Data, &payload); err != nil {
		logctx.L(ctx, h.log).Error("failed to unmarshal email payload, dropping event",
			zap.String("eventID", evt.EventID),
			zap.Error(err),
		)
		return nil // ack — malformed payload will never succeed on retry
	}

	if err := h.sender.Send(ctx, payload.To, payload.Subject, payload.Body); err != nil {
		logctx.L(ctx, h.log).Error("failed to send email",
			zap.String("toHash", auth.EmailHash(payload.To)),
			zap.String("subject", payload.Subject),
			zap.String("eventID", evt.EventID),
			zap.Error(err),
		)
		// Return error to let Watermill retry (at-least-once delivery).
		// The subscriber's consumer group handles retry limits.
		return fmt.Errorf("send email %s: %w", auth.EmailHash(payload.To), err)
	}

	logctx.L(ctx, h.log).Info("email sent", zap.String("toHash", auth.EmailHash(payload.To)), zap.String("subject", payload.Subject))
	return nil
}

// LogNotSent handles email.send.requested on a hub without SMTP: the mail is
// dropped and the log says why. Left in the stream, old mails would all go out
// on the day SMTP is set up.
func LogNotSent(log *zap.Logger) func(context.Context, *eventmodel.Event) error {
	log = log.Named("email-handler")
	return func(ctx context.Context, evt *eventmodel.Event) error {
		var payload auth.EmailPayload
		if err := json.Unmarshal(evt.Data, &payload); err != nil {
			logctx.L(ctx, log).Error("failed to unmarshal email payload, dropping event", zap.String("eventID", evt.EventID), zap.Error(err))
			return nil
		}
		logctx.L(ctx, log).Warn("email not sent: mail is not set up on this hub (SMTP_HOST, SMTP_USERNAME, SMTP_PASSWORD, SMTP_FROM_ADDRESS)",
			zap.String("toHash", auth.EmailHash(payload.To)), zap.String("eventID", evt.EventID))
		return nil
	}
}
