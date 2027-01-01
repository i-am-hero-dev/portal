package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

func (s listStore) SessionsByIDs(_ context.Context, ids []string) ([]model.Session, error) {
	var out []model.Session
	for i := range s.rows {
		for _, id := range ids {
			if s.rows[i].SessionID == id {
				out = append(out, s.rows[i])
			}
		}
	}
	return out, nil
}

func TestSessionsByIDs_HasTheStateOfTheList(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	rows := []model.Session{
		{SessionID: "a", Name: "Paint", LastEventAt: now.Add(-time.Minute)},
		{SessionID: "b", LastEventAt: now.Add(-20 * 24 * time.Hour), Closed: true},
	}
	l, err := NewSessionList(listStore{rows: rows}, func() time.Time { return now })
	require.NoError(t, err)
	got, err := l.SessionsByIDs(context.Background(), []string{"a", "b", "gone"})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "Paint", got[0].DisplayName())
	assert.Equal(t, model.LivenessActive, got[0].State)
	assert.Equal(t, model.EstimateOffline, got[1].Estimate, "an old one is read too")
}
