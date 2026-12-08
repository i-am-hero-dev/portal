package service_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

// memIntervals is an in-memory agentevent.IntervalStorage with the same
// rules as the Mongo one.
type memIntervals struct{ ivs []*model.Interval }

func (m *memIntervals) BindInterval(_ context.Context, sid string, b model.Binding, at time.Time) error {
	open := false
	for _, iv := range m.ivs {
		if iv.SessionID != sid || iv.To != nil {
			continue
		}
		if iv.TaskID == b.TaskID {
			open = true
		} else {
			to := at
			iv.To = &to
		}
	}
	if !open {
		m.ivs = append(m.ivs, &model.Interval{SessionID: sid, TaskID: b.TaskID, TaskKey: b.TaskKey, From: at})
	}
	return nil
}

func (m *memIntervals) CloseIntervals(_ context.Context, sid string, at time.Time) error {
	for _, iv := range m.ivs {
		if iv.SessionID == sid && iv.To == nil {
			to := at
			iv.To = &to
		}
	}
	return nil
}

func (m *memIntervals) pick(match func(*model.Interval) bool) []model.Interval {
	var out []model.Interval
	for _, iv := range m.ivs {
		if match(iv) {
			out = append(out, *iv)
		}
	}
	return out
}

func (m *memIntervals) IntervalsForSession(_ context.Context, sid string) ([]model.Interval, error) {
	return m.pick(func(iv *model.Interval) bool { return iv.SessionID == sid }), nil
}

func (m *memIntervals) IntervalsForTask(_ context.Context, id bson.ObjectID) ([]model.Interval, error) {
	return m.pick(func(iv *model.Interval) bool { return iv.TaskID == id }), nil
}

// memTranscripts is an in-memory agentevent.TranscriptStorage.
type memTranscripts struct {
	docs     map[string]*model.Transcript
	sessions map[string]*model.Session
}

func newMemTranscripts() *memTranscripts {
	return &memTranscripts{docs: map[string]*model.Transcript{}, sessions: map[string]*model.Session{}}
}

func (m *memTranscripts) UpsertTranscript(_ context.Context, t *model.Transcript) error {
	if old, ok := m.docs[t.SessionID]; ok && old.LastAt.After(t.LastAt) {
		return nil
	}
	m.docs[t.SessionID] = t
	return nil
}

func (m *memTranscripts) FindTranscript(_ context.Context, sid string) (*model.Transcript, error) {
	t, ok := m.docs[sid]
	if !ok {
		return nil, agentevent.ErrTranscriptNotFound
	}
	cp := *t
	cp.Turns = nil
	return &cp, nil
}

func (m *memTranscripts) TranscriptsBySessions(_ context.Context, ids []string) ([]model.Transcript, error) {
	var out []model.Transcript
	for _, id := range ids {
		if t, ok := m.docs[id]; ok {
			cp := *t
			cp.Turns = nil
			out = append(out, cp)
		}
	}
	return out, nil
}

func (m *memTranscripts) TurnsRange(_ context.Context, sid string, from, n int) ([]model.Turn, error) {
	t, ok := m.docs[sid]
	if !ok {
		return nil, agentevent.ErrTranscriptNotFound
	}
	return t.Turns[from:min(from+n, len(t.Turns))], nil
}

func (m *memTranscripts) SessionsByIDs(_ context.Context, ids []string) ([]model.Session, error) {
	var out []model.Session
	for _, id := range ids {
		if s, ok := m.sessions[id]; ok {
			out = append(out, *s)
		}
	}
	return out, nil
}
