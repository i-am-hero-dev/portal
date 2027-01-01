// Package github receives events from the iamhero GitHub App (HERO-96).
// This first step only verifies and logs deliveries, so it can be checked
// in the prod logs that GitHub reaches us; storing and using the events
// (delivery badges, HERO-95) comes next.
package github

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/signature"
)

// WebhookPath is where the App is configured to deliver.
const WebhookPath = "/api/v1/github/webhook"

// Webhook verifies and logs GitHub App deliveries.
type Webhook struct {
	secret []byte
	sink   Sink
	log    *zap.Logger
}

// NewWebhook creates the handler; an empty secret rejects every delivery
// (an unsigned webhook would let anyone post fake repo events).
// sink may be nil: events are then only logged.
func NewWebhook(secret string, sink Sink, log *zap.Logger) *Webhook {
	return &Webhook{secret: []byte(secret), sink: sink, log: log.Named("github")}
}

// Register mounts the endpoint. It must be registered before the session
// middleware: GitHub has no session or token, the signature is the auth.
func (w *Webhook) Register(app *fiber.App) {
	app.Post(WebhookPath, w.handle)
}

// ackResponse is the reply GitHub stores in its delivery log.
type ackResponse struct {
	OK bool `json:"ok"`
}

// payloadSummary is the part of any event we log.
type payloadSummary struct {
	Action     string `json:"action"`
	Ref        string `json:"ref"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Sender struct {
		Login string `json:"login"`
	} `json:"sender"`
}

func (w *Webhook) handle(c fiber.Ctx) error {
	body := c.Body()
	if !w.validSignature(c.Get("X-Hub-Signature-256"), body) {
		logctx.L(c.Context(), w.log).Warn("github webhook: bad signature", zap.String("delivery", c.Get("X-GitHub-Delivery")))
		return errx.Unauthorized("bad signature")
	}
	var p payloadSummary
	if err := json.Unmarshal(body, &p); err != nil {
		return errx.Validation("payload is not JSON")
	}
	logctx.L(c.Context(), w.log).Info("github webhook",
		zap.String("event", c.Get("X-GitHub-Event")),
		zap.String("delivery", c.Get("X-GitHub-Delivery")),
		zap.String("action", p.Action), zap.String("ref", p.Ref),
		zap.String("repo", p.Repository.FullName), zap.String("sender", p.Sender.Login))
	if w.sink != nil {
		// A failure returns 500 so the delivery shows red in GitHub and
		// can be redelivered from there.
		if err := dispatch(c.Context(), w.sink, c.Get("X-GitHub-Event"), body); err != nil {
			logctx.L(c.Context(), w.log).Error("github webhook: dispatch", zap.Error(err))
			return err
		}
	}
	return c.JSON(ackResponse{OK: true})
}

// validSignature checks "sha256=<hex hmac of the body>" in constant time;
// an empty secret rejects everything.
func (w *Webhook) validSignature(header string, body []byte) bool {
	return signature.Valid(w.secret, body, header)
}
