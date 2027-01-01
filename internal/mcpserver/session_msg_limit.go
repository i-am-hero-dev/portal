package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Limits of send_session_message. Two agents that answer each other can
// ping-pong without end; these numbers stop that long before the owner's
// sessions drown in messages, and are far above what a person or a sane
// agent sends.
const (
	// sendPerSenderLimit is how many messages one sender may send per
	// sendPerSenderWindow.
	sendPerSenderLimit  = 20
	sendPerSenderWindow = time.Minute
	// sendPerReceiverLimit is how many messages one session may receive per
	// sendPerReceiverWindow, from anyone.
	sendPerReceiverLimit  = 60
	sendPerReceiverWindow = time.Hour
)

// SendLimiter counts events per key in a fixed window; the entitlements
// limiters (Redis in production, memory in tests) satisfy it. Refund takes
// back one count for an attempt that was let through but not carried out.
type SendLimiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (ok bool, retryAfter time.Duration, err error)
	Refund(ctx context.Context, key string) error
}

// WithSendLimiter sets the limiter of send_session_message. Without it the
// tool is not limited (tests that do not care).
func (s *Server) WithSendLimiter(l SendLimiter) *Server {
	s.sendLimit = l
	return s
}

// checkSendLimits counts one message from the sender to the receiving
// session and refuses it when either budget is used up. Nothing is queued by
// the caller on refusal. The sender is the claimed from_session_id when given,
// else the token's actor, so one noisy session does not use up the budget of
// the others behind the same token. Both budgets are the person's, whichever
// tenant they work in: a session is one person's, and another member who names
// it must not use its budget up. A limiter outage lets the message through
// (logged): the limit is a brake, not a gate.
//
// Only messages that are really queued use up a budget. Receiver is counted
// only after the sender passes; when the receiver refuses, the sender's count
// is given back. The returned refund gives back both counts and is for the
// caller to run when the write itself fails; it is never nil.
func (s *Server) checkSendLimits(ctx context.Context, fromSessionID, toSessionID string) (refund func(), err error) {
	refund = func() {}
	if s.sendLimit == nil {
		return refund, nil
	}
	person := limitPerson(ctx)
	sender := fromSessionID
	label := "this session"
	if sender == "" {
		sender = "actor-" + actor.FromContext(ctx, person).ID
		label = "this token"
	}
	fromKey := "sessmsg:from:" + person + ":" + sender
	toKey := "sessmsg:to:" + person + ":" + toSessionID
	ok, wait, err := s.sendLimit.Allow(ctx, fromKey, sendPerSenderLimit, sendPerSenderWindow)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("session message limiter unavailable, allowing", zap.Error(err))
		return refund, nil
	}
	if !ok {
		return refund, limited(wait, "%s sent %d messages in the last minute", label, sendPerSenderLimit)
	}
	ok, wait, err = s.sendLimit.Allow(ctx, toKey, sendPerReceiverLimit, sendPerReceiverWindow)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("session message limiter unavailable, allowing", zap.Error(err))
		return func() { s.refundSend(ctx, fromKey) }, nil
	}
	if !ok {
		s.refundSend(ctx, fromKey)
		return refund, limited(wait, "session %s received %d messages in the last hour", toSessionID, sendPerReceiverLimit)
	}
	return func() { s.refundSend(ctx, fromKey); s.refundSend(ctx, toKey) }, nil
}

// limitPerson is whose budget a message or a room line uses: the person's, else
// (no person known) the tenant's.
func limitPerson(ctx context.Context) string { return actor.OwnerOr(ctx, tenant.Get(ctx)) }

// refundSend gives one count back; a failure only costs the caller one
// message of budget until the window ends, so it is logged, not returned.
func (s *Server) refundSend(ctx context.Context, key string) {
	if err := s.sendLimit.Refund(ctx, key); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("session message limiter refund failed", zap.String("key", key), zap.Error(err))
	}
}

// waitSeconds rounds a wait up to whole seconds, at least 1.
func waitSeconds(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}

// sendLimitedError is a refused send_session_message or room_post. The
// tools turn it into a tool result with IsError and the structured fields
// error "rate_limited", code 429 and retry_after_seconds (see limitedResult),
// so a client program can tell a limit from other failures and knows how long
// to wait; the text says the same for the agent reading it.
type sendLimitedError struct {
	msg  string
	wait int // seconds until the budget frees up, at least 1
}

func (e sendLimitedError) Error() string { return e.msg }

// limited builds a sendLimitedError whose text ends with the wait.
func limited(wait time.Duration, format string, args ...any) sendLimitedError {
	secs := waitSeconds(wait)
	return sendLimitedError{msg: fmt.Sprintf(format, args...) + fmt.Sprintf("; wait %d s", secs), wait: secs}
}

// LimitedOut is the machine-readable part of a refused call, embedded in the
// output of the limited tools. Empty on success.
type LimitedOut struct {
	// Error is "rate_limited" when the call was refused by a budget.
	Error string `json:"error,omitempty"`
	// Code is 429, as an HTTP client would get for the same refusal.
	Code int `json:"code,omitempty"`
	// RetryAfterSeconds is how long to wait before the next try.
	RetryAfterSeconds int `json:"retry_after_seconds,omitempty"`
}

// limitedResult turns a sendLimitedError into an error tool result plus the
// structured fields; ok is false for any other error, which the caller returns
// as is. Nothing was queued or posted for a refused call.
func limitedResult(err error) (res *mcp.CallToolResult, out LimitedOut, ok bool) {
	var le sendLimitedError
	if !errors.As(err, &le) {
		return nil, LimitedOut{}, false
	}
	text := fmt.Sprintf("429 rate_limited: %s (retry_after_seconds=%d)", le.msg, le.wait)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}},
		LimitedOut{Error: "rate_limited", Code: 429, RetryAfterSeconds: le.wait}, true
}
