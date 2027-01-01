package mcpserver

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/sessionrelay"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// maxSessionIDLen bounds a session id, as reply_to_owner does (Claude Code
// uses UUIDs).
const maxSessionIDLen = 200

// SessionBinder keeps the task intervals of sessions: the same records the
// hook writes when it sees a claim_task. It is the agentevent interval
// storage.
type SessionBinder interface {
	BindInterval(ctx context.Context, sessionID string, b eventmodel.Binding, at time.Time) error
	AddReviewInterval(ctx context.Context, sessionID string, b eventmodel.Binding, from, to time.Time) error
}

// SessionReleaser ends what a session does on a task that it released, as the
// hook does on a release.
type SessionReleaser interface {
	EndTask(ctx context.Context, sessionID string, b eventmodel.Binding, at time.Time) error
}

// cleanSessionID trims an optional session_id and refuses an oversized one.
// Empty is fine: the id is optional.
func cleanSessionID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if len(id) > maxSessionIDLen {
		return "", errx.Validation("session_id is longer than 200 characters")
	}
	return id, nil
}

// refuseOtherSession refuses a claim or a release that names a session known
// to be another agent's: the owner's comments would go there, and its own
// running interval would end. Unlike a question the project does not matter: a
// task is linked to the session that works on it. Known means that the hub
// has the session the call does come from. A client that does not name itself
// (Codex, Pi, an older CLI) is believed, and so is one whose name no session
// has: a resumed session whose hook is silent, which is what session_id is for.
func (s *Server) refuseOtherSession(ctx context.Context, sessionID, effect string) error {
	if sessionID == "" {
		return nil
	}
	r, err := s.knownSession(ctx, sessionID)
	if err != nil || r == nil || !knownOther(ctx, r) {
		return err
	}
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		return err
	}
	caller := callerSession(ctx)
	if !slices.ContainsFunc(rows, func(o eventmodel.SessionRow) bool { return o.MadeBy(caller) }) {
		return nil
	}
	return errx.Conflict("session " + r.SessionID + " is not your session. " + effect +
		" Pass your own session id, as in the messages iamhero sends you, or leave session_id out.")
}

// ownSession cleans the session_id a caller gives as its own and returns it as
// iamhero knows it: Codex and Pi show their agent the bare id, the runner
// reports it with a prefix. known is false for an id no hook or runner has
// reported; it is then returned as it was given.
func (s *Server) ownSession(ctx context.Context, given string) (id string, known bool, err error) {
	if id, err = cleanSessionID(given); err != nil || id == "" {
		return "", false, err
	}
	for _, prefix := range []string{"", sessionrelay.CodexPrefix, sessionrelay.PiPrefix} {
		r, err := s.knownSession(ctx, prefix+id)
		if err != nil {
			return "", false, err
		}
		if r != nil {
			return r.SessionID, true, nil
		}
	}
	return id, false, nil
}

// namesItself reports whether the caller's client says which session calls.
func namesItself(ctx context.Context) bool {
	return strings.Contains(actor.FromContext(ctx, "").ID, "#")
}

// asSession makes the caller the known session it named with session_id, so
// two sessions of a client that does not name them itself (Codex, Pi) hold
// claims as two. The session is the same person's; which token reported it says
// nothing, because the runner of such a client has another one than its MCP
// calls. A caller that names its session stays as it is.
func asSession(ctx context.Context, sessionID string) context.Context {
	who, ok := actor.Explicit(ctx)
	if !ok || namesItself(ctx) {
		return ctx
	}
	who.ID += "#" + sessionID
	if who.Name != "" {
		who.Name += " · session " + sessionID
	}
	return actor.Set(ctx, who)
}

// unknownSession tells a caller that its session_id did not say whose claim it
// is, so it does not count on being told apart. "" when that does not matter.
func (s *Server) unknownSession(ctx context.Context, id string, known bool) string {
	if id == "" || known || s.cfg.Sessions == nil || namesItself(ctx) {
		return ""
	}
	return "iamhero does not know session " + id + ": no hook or runner has reported it, so your claims count as your key's, together with other sessions that use it"
}

// bindSession links the session to the claimed task. A session reaches a
// task through the hook's events; when the hook is silent (stale plugin,
// not installed) claim_task with session_id is the only way iamhero learns
// which session took the task, and without that link the owner's comments
// after release have nobody to go to. A failure is logged and does not
// fail the claim, which is already stored.
func (s *Server) bindSession(ctx context.Context, sessionID string, t *taskmodel.Task) {
	if sessionID == "" || s.cfg.SessionBinder == nil {
		return
	}
	b := eventmodel.Binding{ID: bson.NewObjectID(), TaskID: t.ID, TaskKey: t.Key}
	if err := s.cfg.SessionBinder.BindInterval(ctx, sessionID, b, utc.Now()); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("claim: link session", zap.String("task", t.Key), zap.Error(err))
	}
}

// unbindSession takes the session off the released task: it goes on with the
// task it still holds, if there is one. The interval stays as history: the
// last session of a task is found from it.
func (s *Server) unbindSession(ctx context.Context, sessionID string, t *taskmodel.Task) {
	if sessionID == "" || s.cfg.SessionReleaser == nil {
		return
	}
	if err := s.cfg.SessionReleaser.EndTask(ctx, sessionID, eventmodel.Binding{TaskID: t.ID, TaskKey: t.Key}, utc.Now()); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("release: unlink session", zap.String("task", t.Key), zap.Error(err))
	}
}

// asCreator makes the caller the session that creates a task. A client that does
// not name its session itself passes session_id; an id nobody has reported
// changes nothing, the task is then the key's.
func (s *Server) asCreator(ctx context.Context, given string) (as context.Context, note string, err error) {
	sid, known, err := s.ownSession(ctx, given)
	if err != nil || sid == "" {
		return ctx, "", err
	}
	if err := s.refuseOtherSession(ctx, sid, "Nothing was created."); err != nil {
		return nil, "", err
	}
	if !known && !namesItself(ctx) {
		return ctx, "iamhero does not know session " + sid + ", so the task does not say which session created it", nil
	}
	if !known {
		return ctx, "", nil
	}
	return asSession(ctx, sid), "", nil
}
