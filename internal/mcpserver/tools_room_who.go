package mcpserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// roomWho says who acts: the label shown on a line, and the session. The
// session is the explicit from_session_id (it must exist in the tenant), else
// the one the token's actor id names ("token#session") when it is known.
type roomWho struct {
	label, session, machine string
}

func (s *Server) roomWho(ctx context.Context, fromSession string) (roomWho, error) {
	tid := tenant.Get(ctx)
	a := actor.FromContext(ctx, tid)
	fromSession = strings.TrimSpace(fromSession)
	explicit := fromSession != ""
	if !explicit {
		if _, sid, ok := strings.Cut(a.ID, "#"); ok {
			fromSession = sid
		}
	}
	w := roomWho{label: a.Name}
	if w.label == "" {
		w.label = "agent " + a.KeyID()
	}
	if fromSession == "" {
		return w, nil
	}
	if s.cfg.Sessions == nil {
		if explicit {
			return w, errx.Validation("from_session_id is not supported here")
		}
		return w, nil
	}
	row, err := s.cfg.Sessions.GetSession(ctx, fromSession)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		if explicit {
			return w, errx.NotFound("session not found: " + fromSession)
		}
		return w, nil // a token's session part that iamhero does not know
	}
	if err != nil {
		return w, err
	}
	w.session, w.machine = row.SessionID, row.Machine
	if n := row.DisplayName(); n != "" {
		w.label = n
	} else {
		w.label = "session " + shortID(row.SessionID)
	}
	return w, nil
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// roomPostLimit is how many lines one author may post per window: far above
// talk, low enough that two agents answering each other stop quickly.
const (
	roomPostLimit  = 30
	roomPostWindow = time.Minute
)

// checkRoomLimit counts one post for the author (the session, else the
// token's actor) and refuses it when the budget is used up. A limiter outage
// lets the post through (logged): the limit is a brake, not a gate.
func (s *Server) checkRoomLimit(ctx context.Context, w *roomWho) error {
	if s.sendLimit == nil {
		return nil
	}
	person := limitPerson(ctx)
	who, label := w.session, "this session"
	if who == "" {
		who, label = "actor-"+actor.FromContext(ctx, person).ID, "this token"
	}
	ok, wait, err := s.sendLimit.Allow(ctx, "roompost:"+person+":"+who, roomPostLimit, roomPostWindow)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("room post limiter unavailable, allowing", zap.Error(err))
		return nil
	}
	if !ok {
		return limited(wait, "%s posted %d lines in the last minute", label, roomPostLimit)
	}
	return nil
}
