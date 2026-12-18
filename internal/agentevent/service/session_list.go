package service

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

var _ agentevent.SessionList = (*SessionList)(nil)

// SessionList serves the tenant-wide sessions list. It is separate from
// Service because it needs only reads, not the ingest dependencies.
type SessionList struct {
	store agentevent.RecentSessionStorage
	now   func() time.Time
}

// NewSessionList creates the list on the storage; clock nil means utc.Now.
func NewSessionList(store agentevent.RecentSessionStorage, clock func() time.Time) (*SessionList, error) {
	if store == nil {
		return nil, errors.New("agentevent: session storage is required")
	}
	if clock == nil {
		clock = utc.Now
	}
	return &SessionList{store: store, now: clock}, nil
}

// ListSessions returns the sessions with an event in the last week, newest
// first, each with its liveness state.
func (l *SessionList) ListSessions(ctx context.Context) ([]model.SessionRow, error) {
	now := l.now()
	list, err := l.store.RecentSessions(ctx, now.Add(-agentevent.RecentSessionsWindow), agentevent.MaxRecentSessions)
	if err != nil {
		return nil, err
	}
	out := make([]model.SessionRow, 0, len(list))
	for i := range list {
		out = append(out, model.SessionRow{Session: list[i], State: model.SessionState(&list[i], now)})
	}
	return out, nil
}

// GetSession returns one session with its state.
func (l *SessionList) GetSession(ctx context.Context, sessionID string) (*model.SessionRow, error) {
	s, err := l.store.FindSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return &model.SessionRow{Session: *s, State: model.SessionState(s, l.now())}, nil
}

// SetTitle validates and stores the owner's title for a session. Spaces
// are trimmed; an empty title clears it.
func (l *SessionList) SetTitle(ctx context.Context, sessionID, title string) error {
	title = model.CleanSessionName(title)
	if utf8.RuneCountInString(title) > model.MaxSessionTitle {
		return errx.Validation("the title is longer than 200 characters")
	}
	err := l.store.SetTitle(ctx, sessionID, title)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return errx.NotFound("session not found")
	}
	return err
}
