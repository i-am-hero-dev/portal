package service_test

import (
	"context"
	"slices"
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

func (m *memIntervals) SwitchInterval(ctx context.Context, sid string, sw *model.IntervalSwitch) error {
	if sw.Next != nil {
		return m.BindInterval(ctx, sid, *sw.Next, sw.From)
	}
	return m.CloseIntervals(ctx, sid, sw.At)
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

func (m *memIntervals) IntervalsForTasks(_ context.Context, ids []bson.ObjectID) ([]model.Interval, error) {
	return m.pick(func(iv *model.Interval) bool { return slices.Contains(ids, iv.TaskID) }), nil
}

func (*memIntervals) AddReviewInterval(context.Context, string, model.Binding, time.Time, time.Time) error {
	return nil
}

func (m *memIntervals) SpendIntervals(ctx context.Context, ids []bson.ObjectID) ([]model.Interval, error) {
	return m.IntervalsForTasks(ctx, ids)
}

func (*memIntervals) Reviewed(context.Context, string) (bool, error) { return false, nil }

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

func (m *memTranscripts) UsageBySessions(_ context.Context, ids []string, _ model.UsageRange) ([]model.SessionUsage, error) {
	var out []model.SessionUsage
	for _, id := range ids {
		if t, ok := m.docs[id]; ok {
			out = append(out, model.SessionUsage{SessionID: id, Known: t.UsageKnown, Usage: t.Usage, From: t.UsageFrom, Through: t.UsageThrough, LastAt: t.LastAt})
		}
	}
	return out, nil
}

func (m *memTranscripts) CoverageBySessions(ctx context.Context, ids []string) ([]model.SessionUsage, error) {
	out, err := m.UsageBySessions(ctx, ids, model.UsageRange{})
	for i := range out {
		out[i].Usage = nil
	}
	return out, err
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

func (m *memTranscripts) AppendTranscript(_ context.Context, base model.TranscriptCursor, tail *model.Transcript) (bool, error) {
	old := m.docs[tail.SessionID]
	if old == nil || old.Source == nil || !old.Source.Matches(base) {
		return false, nil
	}
	tail.Turns = append(slices.Clone(old.Turns), tail.Turns...)
	tail.TurnTimes = append(slices.Clone(old.TurnTimes), tail.TurnTimes...)
	m.docs[tail.SessionID] = tail
	return true, nil
}

func (m *memTranscripts) ClearTranscriptCursor(_ context.Context, sid string, cursor model.TranscriptCursor) error {
	if doc := m.docs[sid]; doc != nil && doc.Source != nil && doc.Source.Matches(cursor) {
		doc.Source = nil
	}
	return nil
}

func (m *memTranscripts) SessionsForTasks(_ context.Context, ids []bson.ObjectID) ([]model.Session, error) {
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
