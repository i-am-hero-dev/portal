package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// maxSessionIDLen bounds the session id we accept (Claude Code uses UUIDs).
const maxSessionIDLen = 200

// SendToSession queues a direct message for one Claude Code session of the
// caller's tenant. by names the sender as the agent will read it; empty
// means the caller (the owner, or the agent's name). The session must have a
// live channel (agentmsg.NoChannelError otherwise); the message waits in
// agent_messages until the channel polls for it, so it is not lost when the
// session is busy.
func (s *Service) SendToSession(ctx context.Context, sessionID, text, by string) (*agentmsg.Message, error) {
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
	sess, err := s.cfg.Sessions.FindSession(ctx, sessionID)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, errx.NotFound("session not found")
	}
	if err != nil {
		return nil, err
	}
	// The channel is the only way a message reaches a session. Queueing for
	// one that has none would be a message nobody ever reads.
	if !sess.HasLiveChannel(s.now()) {
		return nil, agentmsg.NoChannelError(sessionID)
	}
	if by == "" {
		by = byName(actor.FromContext(ctx, tenant.Get(ctx)))
	}
	now := s.now()
	m := &agentmsg.Message{
		ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), SessionID: sessionID,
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
		return nil, errx.Conflict(fmt.Sprintf("this session sent %d replies in the last %d minutes; wait before replying again",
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
	ids := make([]bson.ObjectID, len(msgs))
	for i := range msgs {
		ids[i] = msgs[i].ID
		msgs[i].DeliveredAt, msgs[i].DeliveredVia = &at, via
	}
	if err := s.cfg.Storage.MarkDelivered(ctx, ids, via, at); err != nil {
		return nil, err
	}
	if _, err := s.cfg.Storage.AckSession(ctx, sessionID, ids, at); err != nil {
		return nil, err
	}
	return msgs, nil
}

// SessionHistory returns the newest direct messages of a session (sent,
// delivered or waiting), newest first, for the sessions page.
func (s *Service) SessionHistory(ctx context.Context, sessionID string, limit int) ([]agentmsg.Message, error) {
	return s.cfg.Storage.RecentForSession(ctx, sessionID, limit)
}
