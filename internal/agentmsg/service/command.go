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
	"iamhero.dev/pkg/tenant"
)

var _ task.CommandSender = (*Service)(nil)

// maxCommandChars leaves room in the 4000-character direct message for the
// label and the reply hint SendCommand wraps around the text.
const maxCommandChars = 3000

// SendCommand delivers the owner's command on a task to the session that
// works on it, as a direct message labelled "owner's instruction".
//
// Which session: the claim holder's, when it can be known, else the last
// session of the task (lastsession.go). A claim holds an actor, "<token>#<
// X-Iamhero-Session header>", not a session, and the header is not
// guaranteed to be the Claude Code session id, so the part after "#" is only
// a guess: it counts when a session with that id exists. Otherwise the task's
// intervals decide (an open one, a still bound session, wins), which is the
// holder's session whenever the hook works.
//
// The first candidate with a live channel gets the message. When none has,
// the error is the refusal for the first candidate (409, "has no iamhero
// channel"), and nothing is queued, so the caller keeps the owner's text.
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
	candidates := s.commandSessions(ctx, t.Key, oid, claimSession(t, now))
	if len(candidates) == 0 {
		return "", errx.Conflict("no Claude Code session is known for " + t.Key + ": claim it from a session with the iamhero hook first")
	}
	for _, sid := range candidates {
		sess, ferr := s.cfg.Sessions.FindSession(ctx, sid)
		if ferr == nil && sess.HasLiveChannel(now) {
			m, serr := s.SendToSession(ctx, sid, commandLine(t.Key, text), "")
			if serr != nil {
				return "", serr
			}
			return m.SessionID, nil
		}
	}
	return "", agentmsg.NoChannelError(candidates[0])
}

// commandLine is what the session reads: the label, the order, and how to
// answer so the answer lands on the task too.
func commandLine(key, text string) string {
	return key + " owner's instruction: " + text + "\n\n(To answer, call reply_to_owner with your session_id and task_key \"" + key +
		"\": the reply is written on the Sessions page and as a comment on the task.)"
}

// claimSession is the session id the active claim holder's actor id ends
// with ("<token>#<session>"), or "".
func claimSession(t *taskmodel.Task, now time.Time) string {
	if !t.Claim.ActiveAt(now) {
		return ""
	}
	if i := strings.LastIndex(t.Claim.ActorID, "#"); i >= 0 {
		return t.Claim.ActorID[i+1:]
	}
	return ""
}

// commandSessions lists the sessions to try, best first and without
// repeats: the holder's guess (only if such a session exists), then the
// task's last session by intervals.
func (s *Service) commandSessions(ctx context.Context, key string, taskID bson.ObjectID, holderGuess string) []string {
	var out []string
	if holderGuess != "" {
		if _, err := s.cfg.Sessions.FindSession(ctx, holderGuess); err == nil {
			out = append(out, holderGuess)
		} else if !errors.Is(err, agentevent.ErrSessionNotFound) {
			s.cfg.Logger.Debug("command: holder session", zap.String("task", key), zap.Error(err))
		}
	}
	ivs, err := s.cfg.Intervals.IntervalsForTask(ctx, taskID)
	if err != nil {
		s.cfg.Logger.Warn("command: task sessions", zap.String("task", key), zap.Error(err))
		return out
	}
	if last := lastInterval(ivs); last != nil && last.SessionID != holderGuess {
		out = append(out, last.SessionID)
	}
	return out
}
