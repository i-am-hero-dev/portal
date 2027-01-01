package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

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
	return s.sendFrom(ctx, bson.NewObjectID(), toID, fromID, text)
}

// SendAs queues a message whose id the caller has stored already: from another session,
// or with fromID "" from the caller itself.
func (s *Service) SendAs(ctx context.Context, id bson.ObjectID, toID, fromID, text string) (*agentmsg.Message, error) {
	if fromID == "" {
		return s.queueSessionMessage(ctx, id, toID, text, "", false)
	}
	return s.sendFrom(ctx, id, toID, fromID, text)
}

func (s *Service) sendFrom(ctx context.Context, id bson.ObjectID, toID, fromID, text string) (*agentmsg.Message, error) {
	fromID = strings.TrimSpace(fromID)
	from, err := s.findSession(ctx, fromID)
	if isNotFound(err) {
		return nil, errx.NotFound("from_session_id: iamhero does not know this session; pass your own id as list_sessions shows it, or leave it out: then no answer comes back")
	}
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
	return s.insertDM(ctx, directMessage{
		id: id, to: strings.TrimSpace(toID), from: fromID, by: "session " + short(fromID),
		head: head, text: text, steer: steer,
	})
}

// directMessage is what insertDM stores.
type directMessage struct {
	id       bson.ObjectID
	to, from string // session ids
	by       string
	// head is our line in front of the text. The limit is for the text alone,
	// or a long session id or machine name would make a full-length answer too
	// long to forward.
	head, text string
	// replyTo is set for a forwarded answer: the id of the message it answers.
	replyTo string
	steer   bool // a "!steer " request was taken off the text
}

// insertDM checks the receiver and stores the message. Unlike
// SendToSession it needs no live channel: the runner relay brings it to
// the session when it is next reachable, and until then it waits.
func (s *Service) insertDM(ctx context.Context, d directMessage) (*agentmsg.Message, error) {
	if utf8.RuneCountInString(d.text) > agentmsg.MaxDirectText {
		return nil, errx.Validation("text is longer than 4000 characters")
	}
	to, err := s.findSession(ctx, d.to)
	if err != nil {
		return nil, err
	}
	// An ended session (SessionEnd) reads nothing: refused here so every
	// sender (MCP, dispatch, a forwarded answer) learns it at once instead
	// of the message waiting until it expires. The MCP tool checks first
	// to name the open alternatives.
	if to.Closed {
		return nil, endedError(d.to)
	}
	// A new message needs a session something still delivers to: its
	// runner names it on every lease (that is its channel heartbeat). A
	// forwarded answer is let through: refusing it would fail the
	// answering session's reply, and it simply expires if nobody takes it.
	if d.replyTo == "" && to.Problem != "" {
		return nil, agentmsg.UndeliverableError(d.to, to.Problem)
	}
	if d.replyTo == "" && !to.Live {
		return nil, agentmsg.SilentError(d.to, to.Machine, to.OldProblem, to.Seen, s.now())
	}
	now := s.now()
	m := &agentmsg.Message{
		ID: d.id, TenantID: tenant.Get(ctx), SessionID: d.to, FromSession: d.from,
		Kind: agentmsg.KindDirect, Text: d.head + d.text, By: d.by,
		CreatedAt: now, ExpireAt: now.Add(agentmsg.Retention),
		IsAnswer: d.replyTo != "", ReplyTo: d.replyTo, Steer: d.steer,
	}
	if err := s.cfg.Storage.Insert(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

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
