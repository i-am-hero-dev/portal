package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// ReplyAndForward stores a session's answer to the owner (ReplyFromSession),
// links it to the message it answers, and, when that message came from
// another session, queues the answer for that session as well. inReplyTo is
// the id of the message being answered (the relay knows it when it is sure);
// without it the answer is tied to a message only when everything waiting
// came from one sender. A failed link or forward is logged, not returned:
// the owner's copy is stored, and a caller that tried again would store a
// second one.
func (s *Service) ReplyAndForward(ctx context.Context, sessionID, text, inReplyTo string) (*agentmsg.Message, error) {
	return s.ReplyAndForwardOnce(ctx, sessionID, text, inReplyTo, "")
}

// ReplyAndForwardOnce is ReplyAndForward with an optional idempotency key.
// The relay posts an answer again when the first post failed or its response
// was lost. A call with the same replyID for the same session stores nothing
// twice: it returns the stored message, and does the link and the forward if
// they are missing. So with a replyID a link or forward that failed for a
// passing reason is an error, and the caller should try again.
func (s *Service) ReplyAndForwardOnce(ctx context.Context, sessionID, text, inReplyTo, replyID string) (*agentmsg.Message, error) {
	m, err := s.storeReplyOnce(ctx, strings.TrimSpace(sessionID), text, replyID)
	if err != nil {
		return nil, err
	}
	err = s.passOn(ctx, m, strings.TrimSpace(inReplyTo))
	if err == nil {
		return m, nil
	}
	logctx.L(ctx, s.cfg.Logger).Warn("link or forward session reply", zap.String("session", m.SessionID), zap.Error(err))
	// A refusal (the asking session has ended) will not change.
	if replyID != "" && errx.HTTPStatus(err) >= http.StatusInternalServerError {
		return nil, fmt.Errorf("link or forward session reply: %w", err)
	}
	return m, nil
}

// storeReplyOnce stores the answer, or returns the one stored under replyID.
func (s *Service) storeReplyOnce(ctx context.Context, sessionID, text, replyID string) (*agentmsg.Message, error) {
	if replyID == "" {
		return s.ReplyFromSession(ctx, sessionID, text)
	}
	if !agentmsg.ValidReplyID(replyID) {
		return nil, errx.Validation("reply_id must be 8-64 characters of letters, digits, - and _")
	}
	if m, err := s.cfg.Storage.FindByReplyID(ctx, sessionID, replyID); err == nil || !isNotFound(err) {
		return m, err
	}
	m, err := s.ReplyFromSession(agentmsg.WithReplyID(ctx, replyID), sessionID, text)
	if errors.Is(err, agentmsg.ErrDuplicateReply) {
		// Two posts with the same id raced; the other one won.
		return s.cfg.Storage.FindByReplyID(ctx, sessionID, replyID)
	}
	return m, err
}

// passOn links the stored answer to its question and forwards it to the
// session that asked. Run again on the same answer it does what is missing.
func (s *Service) passOn(ctx context.Context, reply *agentmsg.Message, inReplyTo string) error {
	if reply.ReplyTo != "" {
		inReplyTo = reply.ReplyTo // linked by an earlier call
	}
	q, why, err := s.answered(ctx, reply, inReplyTo)
	if err != nil {
		return err
	}
	if q == nil {
		if why != "" {
			logctx.L(ctx, s.cfg.Logger).Info("session reply not tied to a message", zap.String("session", reply.SessionID), zap.String("why", why))
		}
		return nil
	}
	if reply.ReplyTo == "" {
		if err := s.cfg.Storage.LinkReply(ctx, reply.ID, q.ID.Hex()); err != nil {
			return err
		}
		reply.ReplyTo = q.ID.Hex()
	}
	if q.FromSession == "" {
		return nil
	}
	if why := notAnswerable(q, reply.CreatedAt); why != "" {
		logctx.L(ctx, s.cfg.Logger).Info("session reply not forwarded", zap.String("session", reply.SessionID), zap.String("why", why))
		return nil
	}
	return s.forward(ctx, q, reply)
}

// notAnswerable says why an answer given at that time to m must not be
// forwarded: m is itself an answer (loops) or older than the reply window; ""
// means forward.
func notAnswerable(m *agentmsg.Message, at time.Time) string {
	switch {
	case m.Room != "":
		return "an answer to a room notification stays with the owner"
	case m.IsAnswer:
		return "an answer to an answer is not forwarded"
	case at.Sub(m.CreatedAt) > DMReplyWindow:
		return "the question is older than the reply window"
	}
	return ""
}

// MaxForwardsPerPair bounds answers one session forwards to another within
// ReplyWindow, on top of the per-session reply limit.
const MaxForwardsPerPair = 10

// forward queues the answer for the session that asked, once.
func (s *Service) forward(ctx context.Context, asked, reply *agentmsg.Message) error {
	id := forwardID(reply.ID)
	if _, err := s.cfg.Storage.FindMessage(ctx, id); err == nil {
		return nil // queued by an earlier call
	} else if !isNotFound(err) {
		return err
	}
	n, err := s.cfg.Storage.CountForwards(ctx, asked.FromSession, reply.SessionID, s.now().Add(-agentmsg.ReplyWindow))
	if err != nil {
		return err
	}
	if n >= MaxForwardsPerPair {
		logctx.L(ctx, s.cfg.Logger).Info("session reply not forwarded", zap.String("session", reply.SessionID), zap.String("why", "pair limit"))
		return nil
	}
	me, err := s.findSession(ctx, reply.SessionID)
	if err != nil {
		return err
	}
	_, err = s.insertDM(ctx, directMessage{
		id: id, to: asked.FromSession, from: reply.SessionID, by: "session " + short(reply.SessionID), replyTo: asked.ID.Hex(),
		head: fmt.Sprintf("[answer from session %s on %s to your message %s; to continue, send a new send_session_message]\n",
			reply.SessionID, machineOf(me.Machine), asked.ID.Hex()),
		text: reply.Text,
	})
	return err
}

// forwardID is the id of the forwarded copy of an answer. It follows from the
// answer's id, so the collection's own unique _id refuses a second copy. The
// first four bytes, the time, stay.
func forwardID(reply bson.ObjectID) bson.ObjectID {
	sum := sha256.Sum256(reply[:])
	id := reply
	copy(id[4:], sum[:])
	return id
}
