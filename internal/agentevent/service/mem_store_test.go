package service_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

// memStore is an in-memory agentevent.Storage with the same session
// semantics as the Mongo one (upsert, unset on unbind).
type memStore struct {
	events   []*model.Event
	sessions map[string]*model.Session
	another  bool // the answer of RunsAnother
}

func newMemStore() *memStore { return &memStore{sessions: map[string]*model.Session{}} }

func (m *memStore) InsertEvent(_ context.Context, e *model.Event) error {
	m.events = append(m.events, e)
	return nil
}

func (m *memStore) FindSession(_ context.Context, id string) (*model.Session, error) {
	if s, ok := m.sessions[id]; ok {
		cp := *s
		return &cp, nil
	}
	return nil, agentevent.ErrSessionNotFound
}

func (m *memStore) SessionsForTasks(_ context.Context, ids []bson.ObjectID) ([]model.Session, error) {
	var out []model.Session
	for _, s := range m.sessions {
		for _, id := range ids {
			if s.TaskID != nil && *s.TaskID == id {
				out = append(out, *s)
			}
		}
	}
	return out, nil
}

func (m *memStore) RecentEvents(_ context.Context, id bson.ObjectID, hook string, limit int) ([]model.Event, error) {
	var out []model.Event
	for i := len(m.events) - 1; i >= 0 && len(out) < limit; i-- {
		e := m.events[i]
		if e.TaskID != nil && *e.TaskID == id && (hook == "" || e.HookEvent == hook) {
			out = append(out, *e)
		}
	}
	return out, nil
}

func (m *memStore) EventTimes(_ context.Context, id bson.ObjectID, since time.Time, _ int) ([]time.Time, error) {
	var out []time.Time
	for i := len(m.events) - 1; i >= 0; i-- {
		if e := m.events[i]; e.TaskID != nil && *e.TaskID == id && !e.ReceivedAt.Before(since) {
			out = append(out, e.ReceivedAt)
		}
	}
	return out, nil
}

func (m *memStore) RunsAnother(context.Context, string, string) (bool, error) { return m.another, nil }

func (m *memStore) MarkOpened(context.Context, string, bson.ObjectID, time.Time) (bool, error) {
	return true, nil
}

func (m *memStore) OpenedDone(context.Context, string) error { return nil }

func (m *memStore) ApplySession(_ context.Context, u *model.SessionUpdate) error {
	s, ok := m.sessions[u.SessionID]
	if !ok {
		s = &model.Session{SessionID: u.SessionID, CreatedAt: u.At}
		m.sessions[u.SessionID] = s
	}
	s.LastEventAt, s.Begun = u.At, s.Begun || u.Begun
	if u.PluginVersion != "" {
		s.PluginVersion = u.PluginVersion
	}
	if u.Machine != "" {
		s.Machine = u.Machine
	}
	if u.LastTool != "" {
		s.LastTool = u.LastTool
	}
	if u.LastHook != "" {
		s.LastHook = u.LastHook
	}
	switch {
	case u.Bind != nil:
		id := u.Bind.TaskID
		s.TaskID, s.TaskKey = &id, u.Bind.TaskKey
		if claim := u.Bind.ID; !claim.IsZero() {
			s.BindID = &claim
		}
	case u.Unbind:
		s.TaskID, s.TaskKey = nil, ""
	}
	switch {
	case u.EndedAt != nil:
		s.EndedAt, s.Closed = u.EndedAt, u.Closed
	case u.Reopen:
		s.EndedAt, s.Closed = nil, false
	}
	return nil
}

func (m *memStore) MoveBinding(_ context.Context, seen *model.Session, to *model.Binding, _ time.Time) (bool, error) {
	s := m.sessions[seen.SessionID]
	s.TaskID, s.TaskKey, s.BindID = nil, "", nil
	if to != nil {
		s.TaskID, s.TaskKey, s.BindID = &to.TaskID, to.TaskKey, &to.ID
	}
	return true, nil
}

func (m *memStore) MachinePluginVersion(_ context.Context, machine, version string) (seen bool, last string, err error) {
	var lastAt time.Time
	for _, s := range m.sessions {
		if s.Machine != machine || s.PluginVersion == "" {
			continue
		}
		if s.PluginVersion == version {
			seen = true
		}
		if s.LastEventAt.After(lastAt) || last == "" {
			last, lastAt = s.PluginVersion, s.LastEventAt
		}
	}
	return seen, last, nil
}
