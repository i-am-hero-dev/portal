// Package mcpserver — tools_session_own.go: the calls that take the caller's
// own session id (ask_owner, join_room) and the mentions of a room line. An
// agent may ask on a task of another project and must get its answer, so the
// project alone does not decide: a session that is the caller's own passes.
// Any other session must work in the project, as for a message.
package mcpserver

import (
	"context"
	"slices"
	"strings"

	"iamhero.dev/internal/agentevent/model"
	roommodel "iamhero.dev/internal/room/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// callerSession is the actor id of the calling claude process, or "" when the
// client does not say which process it is.
func callerSession(ctx context.Context) string {
	return model.MCPCaller(actor.FromContext(ctx, tenant.Get(ctx)).ID)
}

// refuseAsker keeps the answer to a question on t away from a session that is
// neither the caller's own nor works in the task's project nor holds the task.
// An unknown session passes: nothing can reach it.
func (s *Server) refuseAsker(ctx context.Context, sessionID string, t *taskmodel.Task) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	r, err := s.knownSession(ctx, sessionID)
	if err != nil || r == nil || r.MadeBy(callerSession(ctx)) || model.MayHear(r.Projects, &r.Session, t.ID, t.ProjectID) {
		return err
	}
	return s.notYours(ctx, r, projectKeyOf(t.Key), "Nothing was stored.",
		"or leave session_id out and read the answer with get_task")
}

// refuseJoin lets into a room the caller's own session and the sessions of the
// room's project.
func (s *Server) refuseJoin(ctx context.Context, name, sessionID string) error {
	ref, err := roommodel.ParseRoom(name)
	if err != nil {
		return err
	}
	r, err := s.knownSession(ctx, sessionID)
	if err != nil || r == nil || r.MadeBy(callerSession(ctx)) || worksForRoom(r, ref) {
		return err
	}
	if _, err := s.projectByKey(ctx, ref.ProjectKey); err != nil {
		return err // no such room for the caller: say that, not where the session works
	}
	return s.notYours(ctx, r, ref.ProjectKey, "It did not join.",
		"or read the room without joining (room_read)")
}

// refuseSender refuses to sign a room line with a session that is known to be
// another agent's and works elsewhere: it would then count as taking part in
// the room. A client that does not name its session is believed.
func (s *Server) refuseSender(ctx context.Context, name, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	ref, err := roommodel.ParseRoom(name)
	if err != nil {
		return err
	}
	r, err := s.knownSession(ctx, sessionID)
	if err != nil || r == nil || !knownOther(ctx, r) || worksForRoom(r, ref) {
		return err
	}
	if _, err := s.projectByKey(ctx, ref.ProjectKey); err != nil {
		return err
	}
	return s.notYours(ctx, r, ref.ProjectKey, "The line was not written.", "or leave from_session_id out")
}

// knownOther reports that the call certainly comes from another session: both
// sides are named, and either by the same token or on different machines. The
// same machine with another token cannot be told: after a new login the same
// session has one.
func knownOther(ctx context.Context, r *model.SessionRow) bool {
	caller := callerSession(ctx)
	if caller == "" || len(r.MCPCallers) == 0 || r.MadeBy(caller) {
		return false
	}
	token, _, _ := strings.Cut(caller, "#")
	return token == r.TokenID || !slices.ContainsFunc(r.MCPCallers, func(c string) bool {
		return model.CallerHost(c) == model.CallerHost(caller)
	})
}

// refuseMentions refuses a line that mentions a session outside the room: one
// that neither works in the room's project nor takes part in the room.
// A prefix that names no open session, or several, tells nobody and passes.
func (s *Server) refuseMentions(ctx context.Context, name, text, authorSession string) error {
	prefixes := roommodel.Mentions(text)
	if len(prefixes) == 0 || s.cfg.Sessions == nil {
		return nil
	}
	ref, err := roommodel.ParseRoom(name)
	if err != nil {
		return err
	}
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		return err
	}
	caller := callerSession(ctx)
	for _, p := range prefixes {
		r := onlyMatch(rows, p)
		if r == nil || r.Closed || r.SessionID == authorSession || r.MadeBy(caller) || worksForRoom(r, ref) {
			continue
		}
		in, err := s.cfg.Rooms.Listens(ctx, ref.Name, r.SessionID)
		if err != nil {
			return err
		}
		if in {
			continue
		}
		if _, err := s.projectByKey(ctx, ref.ProjectKey); err != nil {
			return err
		}
		if !r.ProjectsKnown {
			return errProjectsUnread
		}
		return errx.Conflict("session " + r.SessionID + " works " + s.worksIn(ctx, r) + ", not in " + ref.ProjectKey +
			", and takes no part in #" + ref.Name + ". The line was not written. room_members lists the sessions you can mention; the session itself can join with join_room.")
	}
	return nil
}

// onlyMatch is the one session whose id starts with the prefix, or nil.
func onlyMatch(rows []model.SessionRow, prefix string) *model.SessionRow {
	var hit *model.SessionRow
	for i := range rows {
		if !strings.HasPrefix(strings.ToLower(rows[i].SessionID), prefix) {
			continue
		}
		if hit != nil {
			return nil
		}
		hit = &rows[i]
	}
	return hit
}

// worksForRoom reports whether the session works in the room's project or
// holds a task of it.
func worksForRoom(r *model.SessionRow, ref roommodel.Ref) bool {
	if r.TaskKey != "" && projectKeyOf(r.TaskKey) == ref.ProjectKey {
		return true
	}
	for _, p := range r.Projects {
		if p.Key == ref.ProjectKey {
			return true
		}
	}
	return false
}

// notYours is the refusal of a session id that is not the caller's own. When
// either side did not name its session, iamhero can only say that it cannot
// tell.
func (s *Server) notYours(ctx context.Context, r *model.SessionRow, want, effect, instead string) error {
	if !r.ProjectsKnown {
		return errProjectsUnread
	}
	why := "is not your session"
	if !knownOther(ctx, r) {
		why = "cannot be recognised as yours (your client or its hook does not name the session)"
	}
	return errx.Conflict("session " + r.SessionID + " " + why + ", and it works " + s.worksIn(ctx, r) + ", not in " + want + ". " + effect +
		" Pass your own session id, as in the messages iamhero sends you, " + instead + ".")
}
