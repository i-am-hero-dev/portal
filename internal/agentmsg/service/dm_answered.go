package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
)

// recentScan is how many of a session's newest messages answered looks at.
const recentScan = 20

// answered finds the direct message a session's answer is for: the owner's
// or another session's. With inReplyTo it must be a direct message to this
// session. Without it, the messages written to the session since its last
// answer (within DMReplyWindow) must all come from one sender — the owner
// counts as a sender — and the newest of them is taken. Anything else is
// ambiguous: nil with the reason, and the answer stays the owner's only.
// Messages newer than the answer are skipped: it may have been stored a while
// ago, by a call that failed after that. A stored time has milliseconds only, so
// one of the same millisecond counts as newer: no session answers that fast.
func (s *Service) answered(ctx context.Context, reply *agentmsg.Message, inReplyTo string) (*agentmsg.Message, string, error) {
	if inReplyTo != "" {
		return s.explicitQuestion(ctx, reply.SessionID, inReplyTo)
	}
	recent, err := s.cfg.Storage.RecentForSession(ctx, reply.SessionID, recentScan)
	if err != nil {
		return nil, "", err
	}
	var newest *agentmsg.Message
	closed := false // a boundary was reached: the scan saw every waiting message
	for i := range recent {
		m := &recent[i]
		if m.CreatedAt.UnixMilli() >= reply.CreatedAt.UnixMilli() { // the answer itself too
			continue
		}
		// The session's previous answer closes everything before it.
		if m.Kind == agentmsg.KindReply || reply.CreatedAt.Sub(m.CreatedAt) > DMReplyWindow {
			closed = true
			break
		}
		if m.Kind != agentmsg.KindDirect || m.NeverShown() {
			continue
		}
		if newest == nil {
			newest = m
		} else if newest.FromSession != m.FromSession {
			return nil, "several senders are waiting and the answer names none (no in_reply_to)", nil
		}
	}
	// A full page with no boundary may hide an older sender beyond it:
	// "one sender" cannot be concluded, so the answer stays the owner's.
	if !closed && len(recent) >= recentScan {
		return nil, "too many messages since the last answer to tell who asked (no in_reply_to)", nil
	}
	return newest, "", nil
}

// explicitQuestion checks a named in_reply_to: a direct message to this
// session; anything else is a reason, not an error.
func (s *Service) explicitQuestion(ctx context.Context, sessionID, inReplyTo string) (*agentmsg.Message, string, error) {
	id, perr := bson.ObjectIDFromHex(inReplyTo)
	if perr != nil {
		return nil, "bad in_reply_to: " + perr.Error(), nil //nolint:nilerr // a malformed id is a reason, not a failure
	}
	m, err := s.cfg.Storage.FindMessage(ctx, id)
	if errx.HTTPStatus(err) == 404 {
		return nil, "in_reply_to not found", nil
	}
	if err != nil {
		return nil, "", err
	}
	if m.SessionID != sessionID || m.Kind != agentmsg.KindDirect {
		return nil, "in_reply_to is not a message to this session", nil
	}
	return m, "", nil
}
