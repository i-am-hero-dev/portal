//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/pkg/utc"
)

func TestReviewsAll_AsTheProjectsRunDefaultsSay(t *testing.T) {
	m := newMoney(t)
	all, err := m.facts.ReviewsAll(m.ctx, m.project)
	require.NoError(t, err)
	assert.False(t, all)
	_, err = m.ses.Collection("run_defaults").InsertOne(m.ctx, bson.M{"tenantID": m.tenant, "projectID": m.project, "reviewEvery": true})
	require.NoError(t, err)
	all, err = m.facts.ReviewsAll(m.ctx, m.project)
	require.NoError(t, err)
	assert.True(t, all)
}

// What the card says of a live session: where it runs, whether it was asked to stop,
// waits for its next message or for a free place.
func TestLive_HowTheSessionIsDoing(t *testing.T) {
	m := newMoney(t)
	_, err := m.facts.Live(m.ctx, bson.NewObjectID())
	require.ErrorIs(t, err, orchestrator.ErrNoRun)
	sent := utc.Now().Add(-time.Minute).Truncate(time.Millisecond)
	id := m.run(2, sent, true, bson.M{"ownerID": m.tenant, "state": "running", "runnerName": "studio", "orchestrator": bson.M{"tick": bson.M{"id": bson.NewObjectID(), "at": sent, "fullAt": utc.Now()}}})
	set := func(change bson.M) *orchestrator.LiveRun {
		_, err := m.ses.Collection("agent_runs").UpdateByID(m.ctx, id, bson.M{"$set": change})
		require.NoError(t, err)
		l, err := m.facts.Live(m.ctx, id)
		require.NoError(t, err)
		return l
	}
	l := set(bson.M{"live": true})
	assert.Equal(t, "studio", l.Machine)
	assert.False(t, l.Stopping || l.Ended || l.Others || l.Idle)
	assert.True(t, l.NoPlaceSince.Equal(sent))
	assert.InDelta(t, 2, l.USD, 1e-9)

	l = set(bson.M{"orchestrator.tick.fullAt": utc.Now().Add(-3 * time.Minute)})
	assert.Zero(t, l.NoPlaceSince, "the computer was silent")
	l = set(bson.M{"orchestrator.tick.endedAt": utc.Now()})
	assert.True(t, l.Idle)
	l = set(bson.M{"cancelRequested": true})
	assert.True(t, l.Stopping)
	assert.False(t, l.Idle)
	l = set(bson.M{"orchestrator.finishAt": utc.Now(), "orchestrator.finishWhy": "it is a day old"})
	assert.True(t, l.Finishing)
	assert.Equal(t, "it is a day old", l.FinishWhy)
}

// A run that is not over is still the one that is live, however long ago it began.
func TestRuns_AnOldRunThatIsNotOver(t *testing.T) {
	m := newMoney(t)
	store := storage.New(m.ses)
	require.NoError(t, store.EnsureIndexes(m.ctx))
	now := utc.Now()
	old := &model.Run{ProjectID: m.project, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: now.AddDate(0, 0, -40)}
	require.NoError(t, store.AddRun(m.ctx, old))
	runs, err := store.Runs(m.ctx, m.project, now.AddDate(0, 0, -30), now.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, old.RunID, runs[0].RunID)
}
