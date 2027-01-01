//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// A move for a conflict stands as a back of the last hand-over until the next one.
func TestUnheldBacks_AConflictBack(t *testing.T) {
	r := newHand(t)
	k, _ := r.back("DEMO-81", "one")
	moved := r.now.Add(-time.Minute)
	r.change(k, bson.M{"statusHistory": []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ConflictBack: true, ChangedAt: moved}}})
	gone, err := r.ses.Collection("task_comments").DeleteMany(r.ctx, bson.M{"taskID": k.ID, "review": bson.M{"$ne": nil}})
	require.NoError(t, err)
	require.EqualValues(t, 1, gone.DeletedCount)
	got := r.unheld("one", "two")["DEMO-81"]
	require.NotNil(t, got.Task)
	assert.True(t, got.Conflict)
	require.NotNil(t, got.Author)
	assert.Equal(t, "one", got.Author.SessionID)
	assert.Equal(t, got.Verdict, r.unheld("one", "two")["DEMO-81"].Verdict, "the same back on every look")

	r.reports(k, handSHA, r.now.Add(-time.Second))
	r.change(k, bson.M{"status": taskmodel.StatusReview})
	assert.NotContains(t, r.unheld("one", "two"), "DEMO-81")
}

// With an open pull request and no verdict a conflict back ranks as a back of a pull request,
// its author is read, and once it is assigned and told no look finds it again.
func TestConflictBack_RankedAndGivenOnce(t *testing.T) {
	r := newHand(t)
	k, _ := r.back("DEMO-81", "one")
	r.change(k, bson.M{"statusHistory": []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ConflictBack: true, ChangedAt: r.now.Add(-time.Minute)}}})
	_, err := r.ses.Collection("task_comments").DeleteMany(r.ctx, bson.M{"taskID": k.ID, "review": bson.M{"$ne": nil}})
	require.NoError(t, err)
	r.insert("task_deliveries", &deliverymodel.Delivery{ID: bson.NewObjectID(), TenantID: r.tenant, ProjectID: r.project, TaskID: k.ID, TaskKey: k.Key,
		PRs: []deliverymodel.PR{{Repo: "acme/app", Number: 1, State: deliverymodel.PROpen, HeadSHA: handSHA, Branch: "hero/DEMO-81"}}})

	steps, err := r.events.Steps(r.ctx, []*taskmodel.Task{k})
	require.NoError(t, err)
	assert.Equal(t, orchestrator.StepOpenPR, steps[k.ID])

	u := r.unheld("one", "two")["DEMO-81"]
	require.NotNil(t, u.Author)
	assert.Equal(t, "one", u.Author.SessionID)
	a := r.given("one", r.now.Add(time.Hour))
	message := u.NewMessageID("one")
	a.MessageID = message.Hex()
	r.change(k, bson.M{"assignment": a})
	r.insert("agent_messages", bson.M{"_id": message, "tenantID": r.tenant, "sessionID": "one", "step": orchestrator.StepOf(message)})
	assert.NotContains(t, r.unheld("one", "two"), "DEMO-81")
}
