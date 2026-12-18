// Package sender formats and delivers one reminder: email via the async
// email event, webhooks via pkg/safehttp.
package sender

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"time"

	"iamhero.dev/internal/reminder/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/safehttp"
)

// EmailSender sends one email; satisfied by auth.AsyncEmailSender.
type EmailSender interface {
	Send(ctx context.Context, to, subject, body string) error
}

// TelegramSender sends a text to a chat; satisfied by *telegram.Client.
type TelegramSender interface {
	Send(ctx context.Context, chatID int64, text string) error
}

// Sender delivers reminders on their channel.
type Sender struct {
	email    EmailSender
	telegram TelegramSender // nil when Telegram is not configured
	http     *http.Client
	baseURL  string // app URL for the task link, e.g. https://iamhero.dev
}

// WithTelegram enables the telegram channel.
func (s *Sender) WithTelegram(t TelegramSender) *Sender {
	s.telegram = t
	return s
}

// New creates a Sender. email may be nil when no email transport exists;
// email reminders then fail with a clear error.
func New(email EmailSender, baseURL string) *Sender {
	return &Sender{email: email, http: safehttp.NewClient(10 * time.Second), baseURL: baseURL}
}

// WebhookPayload is the JSON body POSTed to webhook targets.
type WebhookPayload struct {
	Event      string `json:"event"`
	ReminderID string `json:"reminder_id"`
	TaskKey    string `json:"task_key"`
	TaskTitle  string `json:"task_title"`
	TaskStatus string `json:"task_status"`
	TaskURL    string `json:"task_url"`
	Message    string `json:"message,omitempty"`
	FiredAt    string `json:"fired_at"`
}

// Send delivers r about t. Errors are returned so the activity can retry.
func (s *Sender) Send(ctx context.Context, r *model.Reminder, t *taskmodel.Task, firedAt time.Time) error {
	link := fmt.Sprintf("%s/tasks/%s", s.baseURL, t.ID.Hex())
	switch r.Channel {
	case model.ChannelEmail:
		if s.email == nil {
			return fmt.Errorf("email reminders unavailable: no email transport configured")
		}
		subject := fmt.Sprintf("Reminder: %s %s", t.Key, t.Title)
		body := fmt.Sprintf("%s\n\n%s — %s (status: %s)\n%s\n", r.Message, t.Key, t.Title, t.Status, link)
		// The transport sends HTML. Title and message are written by users and
		// agents: escape them (HERO-342).
		htmlBody := `<div style="white-space:pre-wrap">` + html.EscapeString(body) + `</div>`
		return s.email.Send(ctx, r.Target, subject, htmlBody)
	case model.ChannelTelegram:
		if s.telegram == nil {
			return fmt.Errorf("telegram reminders unavailable: TELEGRAM_BOT_TOKEN not set")
		}
		chatID, err := strconv.ParseInt(r.Target, 10, 64)
		if err != nil {
			return fmt.Errorf("bad telegram chat id %q", r.Target)
		}
		text := fmt.Sprintf("⏰ %s %s\nstatus: %s\n%s", t.Key, t.Title, t.Status, link)
		if r.Message != "" {
			text = r.Message + "\n\n" + text
		}
		return s.telegram.Send(ctx, chatID, text)
	case model.ChannelWebhook:
		if err := safehttp.ValidateWebhookURL(r.Target); err != nil {
			return err
		}
		payload, err := json.Marshal(WebhookPayload{
			Event: "task.reminder", ReminderID: r.ID.Hex(), TaskKey: t.Key, TaskTitle: t.Title,
			TaskStatus: t.Status, TaskURL: link, Message: r.Message, FiredAt: firedAt.Format(time.RFC3339),
		})
		if err != nil {
			return fmt.Errorf("encode webhook payload: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Target, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("build webhook request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "iamhero-reminders")
		resp, err := s.http.Do(req)
		if err != nil {
			return fmt.Errorf("post webhook: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("webhook answered %d", resp.StatusCode)
		}
		return nil
	}
	return fmt.Errorf("unknown reminder channel %q", r.Channel)
}
