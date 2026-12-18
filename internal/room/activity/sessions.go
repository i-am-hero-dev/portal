package activity

import (
	"context"
	"errors"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
)

// Sessions implements room.Sessions on the sessions list.
type Sessions struct {
	List agentevent.SessionList
}

var _ room.Sessions = Sessions{}

// Session returns one session; errx.NotFound when iamhero does not know it.
func (s Sessions) Session(ctx context.Context, id string) (*model.SessionInfo, error) {
	row, err := s.List.GetSession(ctx, id)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, errx.NotFound("session not found: " + id)
	}
	if err != nil {
		return nil, err
	}
	si := info(&row.Session)
	return &si, nil
}

// Recent lists the sessions seen in the last week.
func (s Sessions) Recent(ctx context.Context) ([]model.SessionInfo, error) {
	rows, err := s.List.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.SessionInfo, 0, len(rows))
	for i := range rows {
		out = append(out, info(&rows[i].Session))
	}
	return out, nil
}

// info maps a stored session. A session is open until SessionEnd closed it.
func info(s *eventmodel.Session) model.SessionInfo {
	return model.SessionInfo{ID: s.SessionID, Name: s.DisplayName(), Machine: s.Machine, Open: !s.Closed}
}
