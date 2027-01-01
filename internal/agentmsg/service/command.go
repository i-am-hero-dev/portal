package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

var _ task.CommandSender = (*Service)(nil)

// maxCommandChars leaves room in the 4000-character direct message for the
// label and the reply hint SendCommand wraps around the text.
const maxCommandChars = 3000

// SendCommand delivers the owner's command on a task to the session that
// works on it, as a direct message labelled "owner's instruction".
//
// Which session: the claim holder's, when it can be known (holderSession),
// else the last session of the task (lastsession.go), which is the holder's
// too whenever the hook works.
//
// The first candidate with a live channel gets the message, one whose channel
// is late only when no other can. When none has a live channel, the error is
// the refusal for the first candidate (409), and nothing is queued, so the
// caller keeps the owner's text.
// Only the owner (a user actor) sends commands.
func (s *Service) SendCommand(ctx context.Context, taskID, text string) (string, error) {
	if s.cfg.Sessions == nil || s.cfg.Intervals == nil {
		return "", errors.New("agentmsg: sending commands is not configured")
	}
	if who := actor.FromContext(ctx, tenant.Get(ctx)); who.Type != actor.TypeUser {
		return "", errx.Forbidden("only the owner gives commands")
	}
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", errx.Validation("Type a command first")
	case utf8.RuneCountInString(text) > maxCommandChars:
		return "", errx.Validation("a command is at most 3000 characters")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return "", task.ErrTaskNotFound
	}
	t, err := s.cfg.Tasks.FindByID(ctx, oid)
	if err != nil {
		return "", err
	}
	now := s.now()
	candidates := s.commandSessions(ctx, t.Key, oid, s.holderSession(ctx, t, now))
	if len(candidates) == 0 {
		return "", errx.Conflict("no Claude Code session of yours is known for " + t.Key + ": claim it from a session with the iamhero hook first")
	}
	sid, err := s.reachable(ctx, candidates, now)
	if err != nil {
		return "", err
	}
	m, err := s.SendToSession(ctx, sid, commandLine(t.Key, text), "")
	if err != nil {
		return "", err
	}
	return m.SessionID, nil
}

// reachable picks the candidate a command goes to, or says why the first one
// cannot get it.
func (s *Service) reachable(ctx context.Context, candidates []string, now time.Time) (string, error) {
	refusal := agentmsg.NoChannelError(candidates[0])
	late := ""
	for i, sid := range candidates {
		sess, err := s.cfg.Sessions.FindSession(ctx, sid)
		if err != nil {
			continue
		}
		if sess.PolledLately(now) {
			return sid, nil
		}
		if late == "" && sess.HasLiveChannel(now) {
			late = sid
		}
		if i > 0 {
			continue
		}
		if why := sess.Undeliverable(now); why != "" {
			refusal = agentmsg.UndeliverableError(sid, why)
		} else if sess.Closed {
			refusal = endedError(sid)
		} else {
			refusal = agentmsg.SilentError(sid, sess.Machine, sess.DeliveryProblem, sess.ChannelSeenAt, now)
		}
	}
	if late != "" {
		return late, nil
	}
	return "", refusal
}

// commandLine is what the session reads: the label, the order, and how to
// answer so the answer lands on the task too.
func commandLine(key, text string) string {
	return key + " owner's instruction: " + text + "\n\n(To answer, call reply_to_owner with your session_id and task_key \"" + key +
		"\": the reply is written on the Sessions page and as a comment on the task.)"
}

// holderSession is the session of the active claim holder, or "" when it
// cannot be known or is another member's. A claim holds an actor, "<token>#<X-Iamhero-Session>", and
// that header is what the session's MCP calls name themselves with, not its
// id. Codex and Pi send no header: their claim holds the session id they gave
// claim_task, so that is tried first.
func (s *Service) holderSession(ctx context.Context, t *taskmodel.Task, now time.Time) string {
	if s.cfg.Sessions == nil || !t.Claim.ActiveAt(now) ||
		!t.Claim.HeldFor(actor.OwnerOr(ctx, tenant.Get(ctx)), tenant.Get(ctx)) {
		return ""
	}
	_, name, _ := strings.Cut(t.Claim.ActorID, "#")
	if name == "" {
		return ""
	}
	sess, err := s.cfg.Sessions.FindSession(ctx, name)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		sess, err = s.cfg.Sessions.FindMCPSession(ctx, t.Claim.ActorID)
	}
	if err != nil {
		if !errors.Is(err, agentevent.ErrSessionNotFound) {
			logctx.L(ctx, s.cfg.Logger).Warn("session of the claim holder", zap.String("task", t.Key), zap.Error(err))
		}
		return ""
	}
	return sess.SessionID
}

// commandSessions lists the sessions to try, best first and without
// repeats: the holder's, then the task's last session by intervals.
func (s *Service) commandSessions(ctx context.Context, key string, taskID bson.ObjectID, holder string) []string {
	var out []string
	if holder != "" {
		out = append(out, holder)
	}
	ivs, err := s.ownIntervals(ctx, taskID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("command: task sessions", zap.String("task", key), zap.Error(err))
		return out
	}
	if last := lastInterval(ivs); last != nil && last.SessionID != holder {
		out = append(out, last.SessionID)
	}
	return out
}
