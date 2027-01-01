package mcpserver

import (
	"context"
	"slices"
	"strings"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// changingSession returns the session that changes settings, for the log. One
// that iamhero does not know, or that is not of the calling process, changes
// nothing. A connection that names no process is believed about any session of
// the person: Codex, Pi, and Claude Code with a key that was added by hand.
func (s *Server) changingSession(ctx context.Context, given string) (string, error) {
	sid, known, err := s.ownSession(ctx, given)
	switch {
	case err != nil:
		return "", err
	case sid == "":
		return "", errx.Validation("nothing was changed: pass your own session_id, it goes into the log of the settings")
	case !known:
		return "", errx.Validation("nothing was changed: iamhero does not know session " + sid + ", no hook or runner has reported it. Pass your own session_id")
	}
	r, err := s.knownSession(ctx, sid)
	if err != nil {
		return "", err
	}
	if r == nil || !mayBeFrom(ctx, r) {
		return "", errx.Forbidden("nothing was changed: iamhero cannot tell that session " + sid + " is yours. Pass your own session_id; if it is yours, restart the session, so that its plugin says which one it is")
	}
	return sid, nil
}

// mayBeFrom reports whether the call can come from the session: the calling
// process, when it has a name, is one the hook reported for it. The token may differ: the key
// of a project manager is not the one the hook of the computer uses.
func mayBeFrom(ctx context.Context, r *model.SessionRow) bool {
	_, name, _ := strings.Cut(actor.FromContext(ctx, tenant.Get(ctx)).ID, "#")
	return name == "" || name == r.SessionID || slices.ContainsFunc(r.MCPCallers, func(c string) bool {
		_, own, _ := strings.Cut(c, "#")
		return own == name
	})
}
