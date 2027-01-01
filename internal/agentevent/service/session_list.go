package service

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

var _ agentevent.SessionList = (*SessionList)(nil)

// SessionList serves the tenant-wide sessions list. It is separate from
// Service because it needs only reads, not the ingest dependencies.
type SessionList struct {
	store agentevent.RecentSessionStorage
	now   func() time.Time
	// limits gives the per-project stuck limit; nil means the default for all.
	limits agentevent.StuckLimits
	// holds and machines correct the hook-only estimate with the task's claim
	// and open questions and with the runner's liveness; nil means that
	// source is not read.
	holds    agentevent.HoldReader
	machines agentevent.MachineReader
	// routes tells each session's project; nil means it is not known.
	routes RouteLister
	// keys tells what each session may be given; nil marks nothing.
	keys KeyRights
	log      *zap.Logger
}

// WithLimits makes the list estimate sessions with each project's own limit.
func (l *SessionList) WithLimits(limits agentevent.StuckLimits) *SessionList {
	l.limits = limits
	return l
}

// lookup is the limit by project key; a failed read falls back to the
// default, so a sick projects query never hides the sessions.
func (l *SessionList) lookup(ctx context.Context) func(string) time.Duration {
	def := func(string) time.Duration { return model.DefaultStuckAfter }
	if l.limits == nil {
		return def
	}
	f, err := l.limits.StuckLimits(ctx)
	if err != nil {
		return def
	}
	return f
}

func (l *SessionList) row(s *model.Session, now time.Time, limit func(string) time.Duration) model.SessionRow {
	after := limit(model.ProjectKeyOf(s.TaskKey))
	return model.SessionRow{Session: *s, State: model.SessionState(s, now), Estimate: model.EstimateOf(s, now, after), StuckAfter: after}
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
	return l.read(ctx, now, true, func(ctx context.Context) ([]model.Session, error) {
		return l.store.RecentSessions(ctx, now.Add(-agentevent.RecentSessionsWindow), agentevent.MaxRecentSessions)
	})
}

// SessionsByIDs returns these sessions with their state, however old they are,
// in no order; an unknown one is left out. Projects are not filled.
func (l *SessionList) SessionsByIDs(ctx context.Context, ids []string) ([]model.SessionRow, error) {
	return l.read(ctx, l.now(), false, func(ctx context.Context) ([]model.Session, error) {
		return l.store.SessionsByIDs(ctx, ids)
	})
}

// SessionsHolding returns the person's sessions with these ids and those that
// may hold what is held under these actor ids, the likeliest first.
func (l *SessionList) SessionsHolding(ctx context.Context, ids, actorIDs []string) ([]model.Session, error) {
	return l.store.SessionsHolding(ctx, ids, actorIDs)
}

// read makes the rows of the sessions that find gives. What the rows need and does
// not depend on the sessions is read at the same time as they are; only the holds
// need the tasks of the sessions first.
func (l *SessionList) read(ctx context.Context, now time.Time, projects bool, find func(context.Context) ([]model.Session, error)) ([]model.SessionRow, error) {
	var list []model.Session
	var limit func(string) time.Duration
	var seen map[string]time.Time
	var routes *[]model.Route
	var rights map[string]apitokenmodel.Rights
	var noKeys bool
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { list, err = find(gctx); return err })
	// The rest falls back by itself when it cannot be read.
	g.Go(func() error { limit = l.lookup(gctx); return nil })
	g.Go(func() error { seen = l.runnersSeen(gctx); return nil })
	g.Go(func() error { rights, noKeys = l.readKeys(gctx); return nil })
	if projects {
		g.Go(func() error { routes = l.readRoutes(gctx); return nil })
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	out := make([]model.SessionRow, 0, len(list))
	for i := range list {
		out = append(out, l.row(&list[i], now, limit))
	}
	refineRows(out, l.readHolds(ctx, out), seen, now)
	if routes != nil {
		addProjects(out, *routes)
	}
	l.markKeys(out, rights, noKeys)
	return out, nil
}

// GetSession returns one session with its state.
func (l *SessionList) GetSession(ctx context.Context, sessionID string) (*model.SessionRow, error) {
	rows, err := l.read(ctx, l.now(), true, func(ctx context.Context) ([]model.Session, error) {
		s, err := l.store.FindSession(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		return []model.Session{*s}, nil
	})
	if err != nil {
		return nil, err
	}
	return &rows[0], nil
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
