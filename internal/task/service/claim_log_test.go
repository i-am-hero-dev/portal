package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

func TestClaimNotHeldError_NamesWhoReleasedOrHolds(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 55, 0, 0, time.UTC)
	released := model.ClaimEvent{Action: model.ClaimActionReleased, ByType: "user", At: now.Add(-10 * time.Minute)}
	tests := []struct {
		name string
		task *model.Task
		want string
	}{
		{
			"released by the owner", &model.Task{ClaimLog: []model.ClaimEvent{{Action: model.ClaimActionClaimed, ByName: "A"}, released}},
			"released by the owner at 2026-11-26 15:45 UTC",
		},
		{
			"released by another agent", &model.Task{ClaimLog: []model.ClaimEvent{{Action: model.ClaimActionReleased, ByType: "agent", ByName: "B", At: now}}},
			"released by B at 2026-11-26 15:55 UTC",
		},
		{
			"held by someone else", &model.Task{Claim: &model.Claim{ActorName: "B", ExpiresAt: now.Add(time.Hour)}},
			"claimed by B until 16:55 UTC",
		},
		{
			"expired", &model.Task{Claim: &model.Claim{ActorID: "x", ExpiresAt: now.Add(-time.Minute)}},
			"the claim expired at 2026-11-26 15:54 UTC",
		},
		{"never claimed", &model.Task{}, "the task is not claimed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := claimNotHeldError(tt.task, now)
			assert.ErrorIs(t, err, task.ErrClaimNotHeld)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestStatusChange_By(t *testing.T) {
	assert.Equal(t, "planner", model.StatusChange{ActorType: "agent", ActorName: "planner"}.By())
	assert.Equal(t, "you", model.StatusChange{ActorType: "user", ChangedBy: "u1"}.By())
	assert.Equal(t, "system", model.StatusChange{ChangedBy: "system"}.By())
	assert.Equal(t, "unknown", model.StatusChange{ChangedBy: "tenant-1"}.By(), "old entries did not record the actor: owner and MCP agents were stored alike")
}

func TestTaskService_StatusChange_RecordsAgent(t *testing.T) {
	svc, existing := cancelFixture(t, model.StatusTodo)
	ctx := actor.Set(testCtx(), actor.Actor{ID: "tok-1", Type: actor.TypeAgent, Name: "acme-bot"})
	got, err := svc.Update(ctx, existing.ID.Hex(), &task.UpdateInput{Status: ptr("in_progress")})
	require.NoError(t, err)
	require.Len(t, got.StatusHistory, 1)
	h := got.StatusHistory[0]
	assert.Equal(t, "tok-1", h.ChangedBy)
	assert.Equal(t, "agent", h.ActorType)
	assert.Equal(t, "acme-bot", h.By())
}

// Errors an agent reads never say "you" (that would be the agent itself) and
// name an unnamed agent by its id.
func TestClaimNotHeldError_NamesHoldersForAgents(t *testing.T) {
	now := utc.Now()
	exp := now.Add(time.Hour)
	for name, c := range map[string]*model.Claim{
		"owner":          {ActorType: "user", ActorID: "u1", ExpiresAt: exp},
		"unnamed agent":  {ActorType: "agent", ActorID: "tok1", ExpiresAt: exp},
		"typeless claim": {ActorID: "tok2", ExpiresAt: exp},
	} {
		err := claimNotHeldError(&model.Task{Claim: c}, now)
		assert.NotContains(t, err.Error(), "by you", name)
	}
	assert.Contains(t, claimNotHeldError(&model.Task{Claim: &model.Claim{ActorType: "user", ActorID: "u1", ExpiresAt: exp}}, now).Error(), "claimed by the owner")
	assert.Contains(t, claimNotHeldError(&model.Task{Claim: &model.Claim{ActorType: "agent", ActorID: "tok1", ExpiresAt: exp}}, now).Error(), "claimed by agent tok1")
}
