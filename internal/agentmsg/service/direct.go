package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// maxSessionIDLen bounds the session id we accept (Claude Code uses UUIDs).
const maxSessionIDLen = 200

// SendToSession queues a direct message for one Claude Code session of the
// caller's tenant. by names the sender as the agent will read it; empty
// means the caller (the owner, or the agent's name). The session must have a
// live channel (agentmsg.SilentError otherwise); the message waits in
// agent_messages until the channel polls for it, so it is not lost when the
// session is busy.
func (s *Service) SendToSession(ctx context.Context, sessionID, text, by string) (*agentmsg.Message, error) {
	return s.queueSessionMessage(ctx, bson.NewObjectID(), sessionID, text, by, false)
}

// SendToSessionOnce uses a stable message ID to make work retried by a
// background job idempotent.
func (s *Service) SendToSessionOnce(ctx context.Context, id bson.ObjectID, sessionID, text, by string) (*agentmsg.Message, error) {
	return s.queueSessionMessage(ctx, id, sessionID, text, by, true)
}

func (s *Service) queueSessionMessage(ctx context.Context, id bson.ObjectID, sessionID, text, by string, once bool) (*agentmsg.Message, error) {
	if s.cfg.Sessions == nil {
		return nil, errors.New("agentmsg: sending to sessions is not configured")
	}
	sessionID = strings.TrimSpace(sessionID)
	text = strings.TrimSpace(text)
	switch {
	case sessionID == "" || len(sessionID) > maxSessionIDLen:
		return nil, errx.Validation("session_id is required")
	case text == "":
		return nil, errx.Validation("Type a message first")
	case utf8.RuneCountInString(text) > agentmsg.MaxDirectText:
		return nil, errx.Validation("text is longer than 4000 characters")
	}
	if by == "" {
		by = byName(actor.FromContext(ctx, tenant.Get(ctx)))
	}
	if once {
		if m, err := s.cfg.Storage.FindDirect(ctx, id, sessionID, text, by); err != nil || m != nil {
			return m, err
		}
	}
	sess, err := s.cfg.Sessions.FindSession(ctx, sessionID)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, errx.NotFound("session not found")
	}
	if err != nil {
		return nil, err
	}
	// The channel is the only way a message reaches a session. Queueing for
	// one that has none would be a message nobody ever reads.
	if why := sess.Undeliverable(s.now()); why != "" {
		return nil, agentmsg.UndeliverableError(sessionID, why)
	}
	if sess.Closed {
		return nil, endedError(sessionID)
	}
	if !sess.HasLiveChannel(s.now()) {
		return nil, agentmsg.SilentError(sessionID, sess.Machine, sess.DeliveryProblem, sess.ChannelSeenAt, s.now())
	}

	now := s.now()
	m := &agentmsg.Message{
		ID: id, TenantID: tenant.Get(ctx), SessionID: sessionID,
		Kind: agentmsg.KindDirect, Text: text, By: by,
		CreatedAt: now, ExpireAt: now.Add(agentmsg.Retention),
	}
	if err := s.cfg.Storage.Insert(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

// ReplyFromSession stores a session's answer to the owner on that
// session's feed. It needs no live channel (the answer travels over MCP)
// but the session must exist in the caller's tenant. The reply is acked at
// once: it is for the owner to read, not a message for the session.
func (s *Service) ReplyFromSession(ctx context.Context, sessionID, text string) (*agentmsg.Message, error) {
	if s.cfg.Sessions == nil {
		return nil, errors.New("agentmsg: sessions are not configured")
	}
	sessionID = strings.TrimSpace(sessionID)
	text = strings.TrimSpace(text)
	switch {
	case sessionID == "" || len(sessionID) > maxSessionIDLen:
		return nil, errx.Validation("session_id is required")
	case text == "":
		return nil, errx.Validation("text is required")
	case utf8.RuneCountInString(text) > agentmsg.MaxDirectText:
		return nil, errx.Validation("text is longer than 4000 characters")
	}
	if _, err := s.cfg.Sessions.FindSession(ctx, sessionID); err != nil {
		if errors.Is(err, agentevent.ErrSessionNotFound) {
			return nil, errx.NotFound("session not found")
		}
		return nil, err
	}
	now := s.now()
	n, err := s.cfg.Storage.CountReplies(ctx, sessionID, now.Add(-agentmsg.ReplyWindow))
	if err != nil {
		return nil, err
	}
	// A soft flood guard: count and insert are not atomic, so parallel
	// replies can pass it by a few; that is fine for its purpose.
	if n >= agentmsg.MaxReplies {
		return nil, errx.RateLimited(fmt.Sprintf("this session sent %d replies in the last %d minutes; wait before replying again",
			agentmsg.MaxReplies, int(agentmsg.ReplyWindow.Minutes())))
	}
	m := &agentmsg.Message{
		ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), SessionID: sessionID,
		Kind: agentmsg.KindReply, Text: text, By: byName(actor.FromContext(ctx, tenant.Get(ctx))),
		CreatedAt: now, AckAt: &now, ExpireAt: now.Add(agentmsg.Retention),
	}
	if err := s.cfg.Storage.Insert(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

// ForSession hands the session's pending direct messages to a channel and
// acks them: a channel calls it only when it can show the text to the model
// right away (hook additionalContext, a push into the session).
func (s *Service) ForSession(ctx context.Context, sessionID, via string) ([]agentmsg.Message, error) {
	msgs, err := s.cfg.Storage.PendingForSession(ctx, sessionID, maxPending)
	if err != nil || len(msgs) == 0 {
		return msgs, err
	}
	at := s.now()
	taken := make([]agentmsg.Message, 0, len(msgs))
	for i := range msgs {
		m, err := s.cfg.Storage.TakeDirect(ctx, sessionID, msgs[i].ID, via, at)
		if err != nil {
			if len(taken) == 0 {
				return nil, err
			}
			// Those taken have to be shown now, the others stay for the next time.
			logctx.L(ctx, s.cfg.Logger).Warn("direct messages stay pending", zap.String("session", sessionID), zap.Error(err))
			break
		}
		if m != nil {
			taken = append(taken, *m)
		}
	}
	return s.stillTheirs(ctx, taken), nil
}

// SessionHistory returns the newest direct messages of a session (sent,
// delivered or waiting), newest first, for the sessions page.
func (s *Service) SessionHistory(ctx context.Context, sessionID string, limit int) ([]agentmsg.Message, error) {
	return s.cfg.Storage.RecentForSession(ctx, sessionID, limit)
}

// SessionHistories returns the newest direct messages of the selected sessions.
func (s *Service) SessionHistories(ctx context.Context, sessionIDs []string, limit int) (map[string][]agentmsg.Message, error) {
	return s.cfg.Storage.RecentForSessions(ctx, sessionIDs, limit)
}

// Recall takes a message back that turned out to be void right after it was stored. False:
// somebody took it already, so it counts as sent.
func (s *Service) Recall(ctx context.Context, id bson.ObjectID) (bool, error) {
	return s.cfg.Storage.Recall(ctx, id, s.now())
}

// GiveUp makes sure that a message which may or may not be stored never reaches its session:
// it is taken back, or its id is barred. False: a session or a runner has it.
func (s *Service) GiveUp(ctx context.Context, id bson.ObjectID, sessionID string) (bool, error) {
	recalled, err := s.Recall(ctx, id)
	if err != nil || recalled {
		return recalled, err
	}
	now := s.now()
	m, err := s.cfg.Storage.Bar(ctx, id, sessionID, now)
	if err != nil {
		return false, err
	}
	return m.NeverShown() && (m.LeaseUntil == nil || !m.LeaseUntil.After(now)), nil
}
