package mcpserver

import (
	"context"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// asReviewer makes the caller the session that gives a verdict. unknown says why
// iamhero cannot tell which one that is and what the client can do about it, ""
// when it can.
//
// A claude process names itself on the connection. A client that names nothing
// (Codex, Pi) gives its session_id, and is believed about a session of the same
// person that names nothing either; the claims work the same way.
func (s *Server) asReviewer(ctx context.Context, given string) (as context.Context, unknown string, err error) {
	if own, ok := reviewRun(ctx); ok {
		return own, "", nil
	}
	sid, known, err := s.ownSession(ctx, given)
	if err != nil {
		return nil, "", err
	}
	if err = s.refuseOtherSession(ctx, sid, "Nothing was stored, and a review in progress goes on."); err != nil {
		return nil, "", err
	}
	if namesItself(ctx) {
		unknown, err = s.unknownProcess(ctx)
		return ctx, unknown, err
	}
	switch {
	case sid == "":
		return ctx, "your client does not tell iamhero which session you are. Pass your own session_id (Codex: codex- and $CODEX_THREAD_ID; Pi: pi- and the session id)", nil
	case !known:
		return ctx, "iamhero does not know session " + sid + ": no hook or runner has reported it. Pass your own session_id (Codex: codex- and $CODEX_THREAD_ID; Pi: pi- and the session id), with the iamhero runner running on that computer", nil
	}
	r, err := s.knownSession(ctx, sid)
	if err != nil {
		return nil, "", err
	}
	if r != nil && len(r.MCPCallers) > 0 {
		return ctx, "session " + sid + " names itself in its calls and this call names nobody, so it is not yours. Pass your own session_id", nil
	}
	return asSession(ctx, sid), "", nil
}

// unknownProcess is for a caller whose client names something on the
// connection. An older plugin sends a process id without the time it started,
// which says who calls only when the hook of exactly one session reported it.
func (s *Server) unknownProcess(ctx context.Context) (string, error) {
	who := actor.FromContext(ctx, tenant.Get(ctx)).ID
	if eventmodel.MCPCaller(who) != "" {
		return "", nil
	}
	if s.cfg.Sessions != nil {
		rows, err := s.cfg.Sessions.ListSessions(ctx)
		if err != nil {
			return "", err
		}
		n := 0
		for i := range rows {
			if rows[i].Holds(who) {
				n++
			}
		}
		if n == 1 {
			return "", nil
		}
	}
	return "your iamhero plugin is too old to tell iamhero which session you are. Restart the session: the plugin updates itself on start", nil
}
