package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// SteerPrefix is what a sender types in front of a message to ask that it
// go into the session's running turn (a steer) instead of after it.
const SteerPrefix = "!steer "

// DMReplyWindow is how long after a session-to-session message the
// receiver's answer still goes back to the sender. Later answers are for
// the owner only: the conversation is over.
const DMReplyWindow = 2 * time.Hour

// SendFromSession queues a direct message from one session of the caller's
// tenant to another. It is a message like SendToSession's, plus the sender:
// the text says who wrote and that the answer goes back, and the
// receiver's answer (ReplyAndForward) is queued for the sender too. Both
// sessions must exist in the tenant; nothing about task areas is checked,
// since sessions are the owner's own.
func (s *Service) SendFromSession(ctx context.Context, toID, fromID, text string) (*agentmsg.Message, error) {
	fromID = strings.TrimSpace(fromID)
	from, err := s.findSession(ctx, fromID)
	if err != nil {
		return nil, err
	}
	if fromID == strings.TrimSpace(toID) {
		return nil, errx.Validation("a session cannot message itself")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errx.Validation("Type a message first")
	}
	// The steer request is read before the header goes in front of the
	// text, or the lease could no longer see it.
	rest, steer := strings.CutPrefix(text, SteerPrefix)
	if steer {
		text = strings.TrimSpace(rest)
	}
	// The header names the receiver too: a model that sees only the
	// sender's id passes it to reply_to_owner, and the answer is then filed
	// as the sender's own reply to the owner. The plain final answer (or
	// SendMessage in Claude Code) already goes back by itself.
	head := fmt.Sprintf("[from session %s on %s to you (session %s); just answer: your reply goes back to it by itself. Do not call reply_to_owner for this; if you do, its session_id is %s, never %s]\n",
		fromID, machineOf(from.Machine), strings.TrimSpace(toID), strings.TrimSpace(toID), fromID)
	m, err := s.insertDM(ctx, toID, fromID, head+text, "session "+short(fromID), "", steer)
	return m, err
}

// ReplyAndForward stores a session's answer to the owner (ReplyFromSession),
// links it to the message it answers, and, when that message came from
// another session, queues the answer for that session as well. inReplyTo is
// the id of the message being answered (the relay knows it when it is sure);
// without it the answer is tied to a message only when everything waiting
// came from one sender. A failed link or forward is logged, not returned:
// the owner's copy is stored.
func (s *Service) ReplyAndForward(ctx context.Context, sessionID, text, inReplyTo string) (*agentmsg.Message, error) {
	return s.ReplyAndForwardOnce(ctx, sessionID, text, inReplyTo, "")
}

// ReplyAndForwardOnce is ReplyAndForward with an optional idempotency key.
// A second call with the same replyID for the same session creates and
// forwards nothing and returns the stored message: the relay retries a post
// whose response was lost, and the owner must not get the answer twice.
func (s *Service) ReplyAndForwardOnce(ctx context.Context, sessionID, text, inReplyTo, replyID string) (*agentmsg.Message, error) {
	if replyID != "" {
		if !agentmsg.ValidReplyID(replyID) {
			return nil, errx.Validation("reply_id must be 8-64 characters of letters, digits, - and _")
		}
		if m, err := s.cfg.Storage.FindByReplyID(ctx, strings.TrimSpace(sessionID), replyID); err == nil {
			return m, nil
		} else if !isNotFound(err) {
			return nil, err
		}
		ctx = agentmsg.WithReplyID(ctx, replyID)
	}
	m, err := s.ReplyFromSession(ctx, sessionID, text)
	if errors.Is(err, agentmsg.ErrDuplicateReply) {
		// Two posts with the same id raced; the other one won.
		return s.cfg.Storage.FindByReplyID(ctx, strings.TrimSpace(sessionID), replyID)
	}
	if err != nil {
		return nil, err
	}
	sessionID, text = strings.TrimSpace(sessionID), strings.TrimSpace(text)
	q, why, err := s.answered(ctx, sessionID, strings.TrimSpace(inReplyTo), m.ID)
	if err == nil && q != nil {
		m.ReplyTo = q.ID.Hex()
		err = s.cfg.Storage.LinkReply(ctx, m.ID, m.ReplyTo)
		if err == nil && q.FromSession != "" {
			err = s.forwardIfAnswerable(ctx, q, sessionID, text)
		}
	} else if why != "" {
		s.cfg.Logger.Info("session reply not tied to a message", zap.String("session", sessionID), zap.String("why", why))
	}
	if err != nil {
		s.cfg.Logger.Warn("link or forward session reply", zap.String("session", sessionID), zap.Error(err))
	}
	return m, nil
}

// forwardIfAnswerable forwards the answer unless the question is itself an
// answer (loops) or too old.
func (s *Service) forwardIfAnswerable(ctx context.Context, q *agentmsg.Message, sessionID, text string) error {
	if why := s.notAnswerable(q); why != "" {
		s.cfg.Logger.Info("session reply not forwarded", zap.String("session", sessionID), zap.String("why", why))
		return nil
	}
	return s.forward(ctx, q, sessionID, text)
}

// notAnswerable says why an answer to m must not be forwarded: m is itself
// an answer (loops) or older than the reply window; "" means forward.
func (s *Service) notAnswerable(m *agentmsg.Message) string {
	switch {
	case m.Room != "":
		return "an answer to a room notification stays with the owner"
	case m.IsAnswer:
		return "an answer to an answer is not forwarded"
	case s.now().Sub(m.CreatedAt) > DMReplyWindow:
		return "the question is older than the reply window"
	}
	return ""
}

// MaxForwardsPerPair bounds answers one session forwards to another within
// ReplyWindow, on top of the per-session reply limit.
const MaxForwardsPerPair = 10

// forward queues the answer for the session that asked.
func (s *Service) forward(ctx context.Context, asked *agentmsg.Message, sessionID, text string) error {
	n, err := s.cfg.Storage.CountForwards(ctx, asked.FromSession, sessionID, s.now().Add(-agentmsg.ReplyWindow))
	if err != nil {
		return err
	}
	if n >= MaxForwardsPerPair {
		s.cfg.Logger.Info("session reply not forwarded", zap.String("session", sessionID), zap.String("why", "pair limit"))
		return nil
	}
	me, err := s.findSession(ctx, sessionID)
	if err != nil {
		return err
	}
	head := fmt.Sprintf("[answer from session %s on %s to your message %s; to continue, send a new send_session_message]\n",
		sessionID, machineOf(me.Machine), asked.ID.Hex())
	_, err = s.insertDM(ctx, asked.FromSession, sessionID, head+text, "session "+short(sessionID), asked.ID.Hex(), false)
	return err
}

// insertDM checks the receiver and stores the message. Unlike
// SendToSession it needs no live channel: the runner relay brings it to
// the session when it is next reachable, and until then it waits.
// replyTo is set for a forwarded answer: the id of the message it answers.
// steer records a "!steer " request taken off the text.
func (s *Service) insertDM(ctx context.Context, toID, fromID, text, by, replyTo string, steer bool) (*agentmsg.Message, error) {
	toID = strings.TrimSpace(toID)
	if utf8.RuneCountInString(text) > agentmsg.MaxDirectText+200 {
		return nil, errx.Validation("text is longer than 4000 characters")
	}
	if _, err := s.findSession(ctx, toID); err != nil {
		return nil, err
	}
	now := s.now()
	m := &agentmsg.Message{
		ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), SessionID: toID, FromSession: fromID,
		Kind: agentmsg.KindDirect, Text: text, By: by,
		CreatedAt: now, ExpireAt: now.Add(agentmsg.Retention),
		IsAnswer: replyTo != "", ReplyTo: replyTo, Steer: steer,
	}
	if err := s.cfg.Storage.Insert(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

// findSession loads a session of the caller's tenant; an unknown or
// malformed id is "session not found" (also for another tenant's id).
func (s *Service) findSession(ctx context.Context, id string) (*sessionView, error) {
	if s.cfg.Sessions == nil {
		return nil, errors.New("agentmsg: sessions are not configured")
	}
	if id == "" || len(id) > maxSessionIDLen {
		return nil, errx.Validation("session_id is required")
	}
	sess, err := s.cfg.Sessions.FindSession(ctx, id)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, errx.NotFound("session not found")
	}
	if err != nil {
		return nil, err
	}
	return &sessionView{Machine: sess.Machine}, nil
}

// sessionView is the part of a session the message text needs.
type sessionView struct{ Machine string }

func machineOf(m string) string {
	if m == "" {
		return "an unknown machine"
	}
	return m
}

// short is the first 8 characters of a session id, enough to tell sessions
// apart on the Sessions page.
func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// isNotFound reports whether err is a domain not-found error.
func isNotFound(err error) bool {
	var e *errx.Error
	return errors.As(err, &e) && e.Kind() == errx.KindNotFound
}
