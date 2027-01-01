//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// The task that was handed over again on the backed commit, and then moved back, is
// still one of the backs that wait.
func TestBacks_AHandOverWithoutAFixKeepsTheBack(t *testing.T) {
	s := newHand(t)
	now := s.now.Truncate(time.Millisecond)
	s.open("one", nil)
	k := s.todo("DEMO-41", taskmodel.StatusInProgress)
	s.written(k, "one", firstCommit, now.Add(-3*time.Hour))
	s.verdict(k, taskmodel.ReviewBack, firstCommit, now.Add(-time.Hour))
	s.written(k, "one", firstCommit, now.Add(-30*time.Minute))

	got, err := s.events.Backs(s.ctx, []bson.ObjectID{k.ID}, []string{"one"}, now)
	require.NoError(t, err)
	require.Contains(t, got, k.ID)
	assert.Equal(t, "one", got[k.ID].SessionID)

	unheld, err := s.events.UnheldBacks(s.ctx, &orchestrator.StuckQuery{ProjectID: k.ProjectID, At: now}, []string{"one"})
	require.NoError(t, err)
	require.Len(t, unheld, 1, "it is offered again")
	assert.Equal(t, "DEMO-41", unheld[0].Task.Key)
}
