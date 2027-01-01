package refresh_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

// adds expects one mark to be stored, with a new id as the database gives one.
func (s *site) adds(is func(*model.Mark) bool) {
	s.marks.EXPECT().Add(mock.Anything, mock.MatchedBy(is)).
		Run(func(_ context.Context, m *model.Mark) { m.ID = bson.NewObjectID() }).Return(nil).Once()
}

// approves is the mark that an approval of the owner stores.
func approves(t *testing.T, r records, commit, reason string) model.Mark {
	t.Helper()
	s := newSite(t, r)
	s.adds(func(m *model.Mark) bool { return m.Kind == model.KindApproval && !m.RunGate })
	m, err := s.svc.Approve(owner(), project, commit, reason)
	require.NoError(t, err)
	return *m
}

// holds is the mark that a hold of b, or of a when it is the only commit, stores.
func holds(t *testing.T, r records, by context.Context, reason string) model.Mark {
	t.Helper()
	commit := r.line.Commits[len(r.line.Commits)-1].SHA
	s := newSite(t, r)
	who := actor.FromContext(by, "alice")
	s.adds(func(m *model.Mark) bool {
		return m.Kind == model.KindHold && m.SHA == commit && m.Reason == reason && m.ByName == who.Name && m.ByType == who.Type
	})
	m, err := s.svc.Hold(by, project, commit, reason)
	require.NoError(t, err)
	return *m
}

// has expects the mark in force to be read.
func (s *site) has(m model.Mark) {
	s.marks.EXPECT().Get(mock.Anything, project, m.ID).Return(&m, nil).Once()
}

// ends expects the clearing of m by the named one, with the RunGate or without.
func (s *site) ends(m model.Mark, by string, gate bool) {
	who := mock.MatchedBy(func(a *actor.Actor) bool { return a.Name == by })
	s.marks.EXPECT().Clear(mock.Anything, project, m.ID, who, mock.Anything, gate).
		RunAndReturn(func(_ context.Context, _, _ bson.ObjectID, a *actor.Actor, at time.Time, _ bool) (*model.Mark, error) {
			m.ClearedAt, m.ClearedByName = &at, a.Name
			return &m, nil
		}).Once()
}

// clears ends the mark and expects who ends it.
func clears(t *testing.T, r records, by context.Context, m model.Mark, name string, gate bool) {
	t.Helper()
	s := newSite(t, r)
	s.has(m)
	s.ends(m, name, gate)
	out, err := s.svc.Clear(by, project, m.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, name, out.ClearedByName)
	assert.Equal(t, []string{"acme/app"}, s.started)
}
