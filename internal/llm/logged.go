package llm

import (
	"context"
	"errors"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	openaisdk "github.com/openai/openai-go/v2"

	"go.uber.org/zap"

	"iamhero.dev/internal/llm/model"
	"iamhero.dev/pkg/outcall"
)

// Logged wraps a Client so every call writes one outbound-call line: provider,
// model, duration, prompt size and token counts. Prompts and answers are
// never logged, only their length. Wrap each provider client (not the
// fallback) so a failed primary and the secondary each get their own line.
type Logged struct {
	inner  Client
	target string
	log    *zap.Logger
}

var _ Client = (*Logged)(nil)

// NewLogged wraps inner; target names the provider in the lines.
func NewLogged(inner Client, target string, log *zap.Logger) *Logged {
	return &Logged{inner: inner, target: target, log: log}
}

// providerStatus returns the HTTP status a provider SDK error carries, 0 when
// the error is not an API error (network, timeout). The SDK error text is not
// logged: it quotes the request URL and the raw response, which can echo the
// prompt (task text).
func providerStatus(err error) int {
	var a *anthropicsdk.Error
	if errors.As(err, &a) {
		return a.StatusCode
	}
	var o *openaisdk.Error
	if errors.As(err, &o) {
		return o.StatusCode
	}
	return 0
}

// errFields is the failure part of a line: status when there is one. The kind
// is added by outcall.
func errFields(err error) []zap.Field {
	if err == nil {
		return nil
	}
	return []zap.Field{zap.Int("status", providerStatus(err))}
}

// promptChars is the size of everything sent as prompt, in characters.
func promptChars(req *model.CompletionRequest) int {
	n := len(req.SystemPrompt)
	for _, m := range req.Messages {
		n += len(m.Content)
	}
	return n
}

// Complete forwards and logs.
func (l *Logged) Complete(ctx context.Context, req *model.CompletionRequest) (*model.CompletionResponse, error) {
	call := outcall.Start(ctx, l.log, l.target, "complete", 0)
	resp, err := l.inner.Complete(ctx, req)
	fields := []zap.Field{zap.Int("prompt_chars", promptChars(req)), zap.Int("max_tokens", req.MaxTokens)}
	if resp != nil {
		fields = append(fields, zap.String("model", resp.Model),
			zap.Int64("tokens_in", resp.Usage.InputTokens), zap.Int64("tokens_out", resp.Usage.OutputTokens),
			zap.Int("answer_chars", len(resp.Content)))
	}
	call.End(err, append(fields, errFields(err)...)...)
	return resp, err
}

// Close closes the wrapped client.
func (l *Logged) Close() error { return l.inner.Close() }

// Inner returns the wrapped client, so a caller (or a test) can check which
// provider sits under the logging.
func (l *Logged) Inner() Client { return l.inner }
