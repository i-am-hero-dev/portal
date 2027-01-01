package activity

import (
	"context"
	"errors"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Finder reads the stored sessions of the person with these ids; an unknown
// id is left out.
type Finder interface {
	SessionsByIDs(ctx context.Context, ids []string) ([]eventmodel.Session, error)
}

// Sessions implements room.Sessions on the sessions list. Many at once come
// from the store: a room needs no estimate of what each session is doing, and
// the list reads four collections for it.
type Sessions struct {
	List  agentevent.SessionList
	Store Finder
}

var _ room.Sessions = Sessions{}

// Session returns one session; errx.NotFound when iamhero does not know it or
// it is another member's. The room hands a person's line in full to every
// session it finds here, so this is checked here and not only in the list.
func (s Sessions) Session(ctx context.Context, id string) (*model.SessionInfo, error) {
	row, err := s.List.GetSession(ctx, id)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, errx.NotFound("session not found: " + id)
	}
	if err != nil {
		return nil, err
	}
	if !row.SeenBy(person(ctx)) {
		return nil, errx.NotFound("session not found: " + id)
	}
	si := info(&row.Session)
	return &si, nil
}

// ByID implements room.Sessions; a session of another member is left out.
func (s Sessions) ByID(ctx context.Context, ids []string) (map[string]model.SessionInfo, error) {
	if len(ids) == 0 {
		return nil, nil //nolint:nilnil // no ids, no sessions
	}
	found, err := s.Store.SessionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.SessionInfo, len(found))
	for i := range found {
		if found[i].SeenBy(person(ctx)) {
			out[found[i].SessionID] = info(&found[i])
		}
	}
	return out, nil
}

// Recent lists the person's sessions seen in the last week.
func (s Sessions) Recent(ctx context.Context) ([]model.SessionInfo, error) {
	rows, err := s.List.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.SessionInfo, 0, len(rows))
	for i := range rows {
		if !rows[i].SeenBy(person(ctx)) {
			continue
		}
		out = append(out, info(&rows[i].Session))
	}
	return out, nil
}

func person(ctx context.Context) string { return actor.OwnerOr(ctx, tenant.Get(ctx)) }

// info maps a stored session. A session is open until SessionEnd closed it.
func info(s *eventmodel.Session) model.SessionInfo {
	return model.SessionInfo{ID: s.SessionID, Name: s.DisplayName(), Machine: s.Machine, Open: !s.Closed}
}
