// Package webhook — inbound.go turns posts to /hooks/in/<token> into inbox items.
package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// MaxInboundBody caps what one post may store.
const MaxInboundBody = 64 << 10

// ErrBadHook is returned for unknown tokens (the URL looks the same whether
// the token never existed or was deleted).
var ErrBadHook = errx.NotFound("unknown hook")

// ErrBadSignature is returned when X-Iamhero-Signature is missing or does not
// match the body, and for old hooks that have no signing secret (they have to
// be recreated). One message for all three so a caller learns nothing extra.
var ErrBadSignature = errx.Unauthorized("missing or invalid X-Iamhero-Signature")

// Receive captures body into the inbox of the hook's owner. signature is the
// X-Iamhero-Signature header and timestamp the X-Iamhero-Timestamp one; both are checked before the body is parsed.
func (s *Service) Receive(ctx context.Context, token string, body []byte, contentType, signature, timestamp string) error {
	if !strings.HasPrefix(token, "ihk_") {
		return ErrBadHook
	}
	h, err := s.store.HookByTokenHash(ctx, hashToken(token))
	if errors.Is(err, ErrNotFound) {
		return ErrBadHook
	}
	if err != nil {
		return err
	}
	if len(body) > MaxInboundBody {
		return errx.Validation("payload too large")
	}
	if err := s.verifyHook(h, body, signature, timestamp); err != nil {
		return err
	}
	content := ExtractContent(body, contentType)
	if content == "" {
		return errx.Validation("empty payload")
	}
	ctx = tenant.Set(ctx, h.TenantID)
	ctx = actor.Set(ctx, actor.Actor{ID: h.ID.Hex(), Type: actor.TypeSystem, Name: "webhook: " + h.Name})
	if _, err := s.inbox.Capture(ctx, content, thoughtmodel.SourceWebhook); err != nil {
		return err
	}
	if err := s.store.TouchHook(ctx, h.ID, utc.Now()); err != nil {
		s.log.Debug("touch inbound hook", zap.Error(err))
	}
	return nil
}

// verifyHook checks the signature (see checkSignature). hmac.Equal compares
// in constant time so the signature cannot be guessed byte by byte from
// response timing.
func (s *Service) verifyHook(h *InboundHook, body []byte, signature, timestamp string) error {
	if h.SecretEnc == "" || signature == "" {
		return ErrBadSignature
	}
	secret, err := s.keys.Open(h.SecretEnc, PurposeInboundSecret, h.ID.Hex())
	if err != nil {
		return fmt.Errorf("decrypt inbound hook secret: %w", err)
	}
	legacy, err := checkSignature([]byte(secret), body, signature, timestamp)
	if err != nil {
		return err
	}
	if legacy {
		s.log.Warn("inbound hook used the legacy signature without a timestamp",
			zap.String("hook", h.ID.Hex()), zap.Time("legacyUntil", LegacySignatureUntil))
	}
	return nil
}

// ExtractContent picks the text to capture: for JSON, the first of
// content/text/message, or title plus body/description; otherwise the
// whole body as text.
func ExtractContent(body []byte, contentType string) string {
	raw := strings.TrimSpace(string(body))
	if strings.Contains(contentType, "json") || strings.HasPrefix(raw, "{") {
		var m map[string]any
		if json.Unmarshal(body, &m) == nil {
			str := func(k string) string {
				if v, ok := m[k].(string); ok {
					return strings.TrimSpace(v)
				}
				return ""
			}
			for _, k := range []string{"content", "text", "message"} {
				if v := str(k); v != "" {
					return v
				}
			}
			if title := str("title"); title != "" {
				detail := str("body")
				if detail == "" {
					detail = str("description")
				}
				return strings.TrimSpace(title + "\n" + detail)
			}
		}
	}
	return raw
}
