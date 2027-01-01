package service

import (
	"context"
	"slices"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/logctx"
)

// KeyRights tells what each key of the person lets a session be given.
type KeyRights func(ctx context.Context) (map[string]apitokenmodel.Rights, error)

// WithKeys makes the list mark what each session may be given.
func (l *SessionList) WithKeys(rights KeyRights) *SessionList {
	l.keys = rights
	return l
}

// SessionsWithProjects is SessionsByIDs with the project of each.
func (l *SessionList) SessionsWithProjects(ctx context.Context, ids []string) ([]model.SessionRow, error) {
	return l.read(ctx, l.now(), true, func(ctx context.Context) ([]model.Session, error) {
		return l.store.SessionsByIDs(ctx, ids)
	})
}

// ListSessionsWith reads the recent sessions and those of ids that are not among them,
// so that keys, rules and runners are read once for all.
func (l *SessionList) ListSessionsWith(ctx context.Context, ids []string) ([]model.SessionRow, error) {
	now := l.now()
	return l.read(ctx, now, true, func(ctx context.Context) ([]model.Session, error) {
		list, err := l.store.RecentSessions(ctx, now.Add(-agentevent.RecentSessionsWindow), agentevent.MaxRecentSessions)
		if err != nil {
			return nil, err
		}
		missing := slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
			return slices.ContainsFunc(list, func(s model.Session) bool { return s.SessionID == id }) //nolint:gocritic // a page of rows
		})
		if len(missing) == 0 {
			return list, nil
		}
		older, err := l.store.SessionsByIDs(ctx, missing)
		return append(list, older...), err
	})
}

// readKeys: unread is true when the keys could not be read.
func (l *SessionList) readKeys(ctx context.Context) (rights map[string]apitokenmodel.Rights, unread bool) {
	if l.keys == nil {
		return nil, false
	}
	rights, err := l.keys(ctx)
	if err != nil {
		logctx.L(ctx, l.log).Warn("what the keys of the sessions may do", zap.Error(err))
	}
	return rights, err != nil
}

// markKeys: a session whose key is not recorded yet or not found may be given nothing.
// With the keys unread the rules count as not read too, so that nothing is handed out.
func (l *SessionList) markKeys(rows []model.SessionRow, rights map[string]apitokenmodel.Rights, unread bool) {
	if l.keys == nil {
		return
	}
	for i := range rows {
		r := &rows[i]
		key, known := rights[r.TokenID]
		r.KeyRole, r.KeyUnknown = key.Role, !known
		r.NoWork, r.NoReview = !key.Works, !key.Reviews
		r.ProjectsKnown = r.ProjectsKnown && !unread
	}
}
