package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

type listStore struct {
	agentevent.RecentSessionStorage
	rows []model.Session
}

func (s listStore) RecentSessions(context.Context, time.Time, int) ([]model.Session, error) {
	return s.rows, nil
}

type projectLimits struct {
	m   map[string]time.Duration
	err error
}

func (p projectLimits) StuckLimits(context.Context) (func(string) time.Duration, error) {
	if p.err != nil {
		return nil, p.err
	}
	return func(k string) time.Duration {
		if d, ok := p.m[k]; ok {
			return d
		}
		return model.DefaultStuckAfter
	}, nil
}

// The page labels a session with its own project's limit: 20 minutes of
// silence is stuck for a project set to 10 and active for one set to 60.
func TestSessionList_EstimateUsesTheProjectLimit(t *testing.T) {
	quick, slow := holder(20*time.Minute), holder(20*time.Minute)
	quick.SessionID, quick.TaskKey = "quick", "FAST-1"
	slow.SessionID, slow.TaskKey = "slow", "SLOW-1"
	l, err := NewSessionList(listStore{rows: []model.Session{quick, slow}}, func() time.Time { return t0 })
	require.NoError(t, err)
	l.WithLimits(projectLimits{m: map[string]time.Duration{"FAST": 10 * time.Minute, "SLOW": time.Hour}})

	rows, err := l.ListSessions(context.Background())
	require.NoError(t, err)
	assert.Equal(t, model.EstimateStuck, rows[0].Estimate)
	assert.Equal(t, 10*time.Minute, rows[0].StuckAfter)
	assert.Equal(t, model.EstimateActive, rows[1].Estimate)
}

// A projects query that fails must not hide the sessions: the default applies.
func TestSessionList_LimitErrorFallsBackToDefault(t *testing.T) {
	s := holder(20 * time.Minute)
	l, err := NewSessionList(listStore{rows: []model.Session{s}}, func() time.Time { return t0 })
	require.NoError(t, err)
	l.WithLimits(projectLimits{err: errors.New("db down")})
	rows, err := l.ListSessions(context.Background())
	require.NoError(t, err)
	assert.Equal(t, model.EstimateStuck, rows[0].Estimate)
}
