//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
)

// ran stores an own run of the role that looked at a moment; done: it finished its turn.
func (r *handRig) ran(role model.Role, at time.Time, done bool, log *model.Log) bson.ObjectID {
	r.t.Helper()
	id := bson.NewObjectID()
	require.NoError(r.t, storage.New(r.ses).AddRun(r.ctx, &model.Run{ProjectID: r.project, RunID: id, Role: role, At: at, Through: at, Log: log}))
	state, code := "failed", 1
	if done {
		state, code = "cleaned", 0
	}
	r.insert("agent_runs", bson.M{"_id": id, "tenantID": r.tenant, "state": state, "exitCode": code})
	return id
}

// Told are the orchestrator's runs since a moment that finished their turn, with what
// woke them and what they passed over.
func TestTold_TheRunsThatFinished(t *testing.T) {
	r := newHand(t)
	log := model.NewLog([]model.Reason{{Kind: model.EventNobody, TaskKey: "DEMO-2"}})
	log.Missed = []string{"DEMO-2"}
	want := r.ran(model.RoleOrchestrator, r.now, true, log)
	r.ran(model.RoleOrchestrator, r.now, false, log)
	r.ran(model.RoleOrchestrator, r.now.Add(-7*time.Hour), true, log)
	r.ran(model.RoleExecutor, r.now, true, log)
	got, err := r.events.Told(r.ctx, r.project, r.now.Add(-6*time.Hour))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, want, got[0].RunID)
	assert.WithinDuration(t, r.now, got[0].Through, time.Millisecond)
	assert.Equal(t, log.Woke, got[0].Log.Woke)
	assert.Equal(t, log.Missed, got[0].Log.Missed)
	assert.Empty(t, got[0].Log.MissedComments)

	log.MissedComments = []string{"0000000000000000000000a2"}
	require.NoError(t, storage.New(r.ses).SetSteps(r.ctx, want, log))
	got, err = r.events.Told(r.ctx, r.project, r.now.Add(-6*time.Hour))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, log.MissedComments, got[0].Log.MissedComments)
}
