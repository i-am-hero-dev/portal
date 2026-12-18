// Package telegram sends plain text messages through a Telegram bot
// (Bot API sendMessage). Used for reminder notifications.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// apiBase is the Bot API endpoint; a var so tests can point it elsewhere.
var apiBase = "https://api.telegram.org"

// Client sends messages as one bot.
type Client struct {
	token string
	http  *http.Client
}

// New creates a client for the bot token (from BotFather).
func New(token string) *Client {
	return &Client{token: token, http: &http.Client{Timeout: 10 * time.Second}}
}

type sendMessage struct {
	ChatID             int64  `json:"chat_id"`
	Text               string `json:"text"`
	DisableLinkPreview bool   `json:"disable_web_page_preview"`
}

type apiResponse struct {
	OK          bool   `json:"ok"`
	Description string `json:"description"`
}

// Send posts text to chatID. The token is never included in errors.
func (c *Client) Send(ctx context.Context, chatID int64, text string) error {
	body, err := json.Marshal(sendMessage{ChatID: chatID, Text: text, DisableLinkPreview: true})
	if err != nil {
		return fmt.Errorf("encode telegram message: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+"/bot"+c.token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build telegram request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error carries the URL (and so the token): report only the cause.
		return fmt.Errorf("send telegram message: %w", unwrapURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	var r apiResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&r); err != nil {
		return fmt.Errorf("telegram answered %d", resp.StatusCode)
	}
	if !r.OK {
		return fmt.Errorf("telegram: %s", r.Description)
	}
	return nil
}

func unwrapURL(err error) error {
	type unwrapper interface{ Unwrap() error }
	if u, ok := err.(unwrapper); ok && u.Unwrap() != nil { //nolint:errorlint // only the outer *url.Error is stripped
		return u.Unwrap()
	}
	return err
}
