package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// TestHeldClaimThisCycle_SnoozeDoesNotStartANewCycle: the stale "snooze" call
// appends a todo to todo entry; it must not move the cycle start past the
// agent's claim, or the agent could rewrite the scenarios (HERO-328).
func TestHeldClaimThisCycle_SnoozeDoesNotStartANewCycle(t *testing.T) {
	now := utc.Now()
	tk := &model.Task{
		ClaimLog: []model.ClaimEvent{{Action: model.ClaimActionClaimed, At: now.Add(-time.Hour), ByType: "agent", ByID: "tok1", ByName: "bot"}},
		StatusHistory: []model.StatusChange{
			{From: "in_progress", To: "todo", ChangedBy: "tok1", ActorType: "agent", ChangedAt: now.Add(-30 * time.Minute)},
			{From: "todo", To: "todo", ChangedBy: "system", Reason: "snoozed", ChangedAt: now.Add(-time.Minute)},
		},
	}
	who := actor.Actor{Type: actor.TypeAgent, ID: "tok1", Name: "bot"}
	require.True(t, heldClaimThisCycle(tk, who, now))
}

// Only the very session holding the claim marks what it adds; another
// session of the same token (the author in a second terminal) and the owner
// add scenarios that count; an owner's edit clears the mark.
func TestScenarioGuard_SessionAddsAreMarkedDuringWork(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Claim: &model.Claim{ActorID: "tok-1#work", ActorType: "agent", ExpiresAt: utc.Now().Add(time.Hour)}}
	svc, mem := newScenarioFixture(t, tk)
	worker := actor.Set(testCtx(), actor.Actor{ID: "tok-1#work", Type: actor.TypeAgent, Name: "Claude"})
	author := actor.Set(testCtx(), actor.Actor{ID: "tok-1#author", Type: actor.TypeAgent, Name: "Claude"})

	_, err := svc.SetScenarios(worker, tk.ID.Hex(), []task.ScenarioInput{{Text: scenA}})
	require.NoError(t, err)
	_, err = svc.SetScenarios(author, tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: scenA}, {Text: scenB}})
	require.NoError(t, err)
	_, err = svc.SetScenarios(testCtx(), tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: scenA}, {ID: "S2", Text: scenB}, {Text: scenC}})
	require.NoError(t, err)
	require.True(t, mem.t.Scenarios[0].AddedDuringWork, "the working session's own addition waits for the owner")
	require.False(t, mem.t.Scenarios[1].AddedDuringWork, "another session of the same token counts as usual")
	require.False(t, mem.t.Scenarios[2].AddedDuringWork, "the owner's counts")

	_, err = svc.SetScenarios(testCtx(), tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: "Scenario: a\nThen the owner's words"}, {ID: "S2", Text: scenB}, {ID: "S3", Text: scenC}})
	require.NoError(t, err)
	require.False(t, mem.t.Scenarios[0].AddedDuringWork, "the owner rewrote it: it is theirs")
}
