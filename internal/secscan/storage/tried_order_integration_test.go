//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/utc"
)

// A failed at t1 and t3, B at t2: the late mark of t1 leaves A behind B.
func TestMongo_ALateFailureMarkDoesNotMoveBack(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 1, at), finding(project, 2, at.Add(time.Second))}))
	got, err := s.Waiting(ctx, 10)
	require.NoError(t, err)
	a, b := got[0].ID, got[1].ID

	require.NoError(t, s.Tried(ctx, a, at.Add(3*time.Minute)))
	require.NoError(t, s.Tried(ctx, b, at.Add(2*time.Minute)))
	require.NoError(t, s.Tried(ctx, a, at.Add(time.Minute)))

	got, err = s.Waiting(ctx, 1)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, b, got[0].ID, "the reserved place")
	all, err := s.Waiting(ctx, 10)
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, at.Add(3*time.Minute), all[1].TriedAt.UTC())
}
