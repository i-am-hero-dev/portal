package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The hold ends into todo between the read of the task and the claim: the claim still starts it.
func TestClaimTask_TheHoldEndedMeanwhile(t *testing.T) {
	r := newRig(t)
	r.work.Status, r.work.HeldFrom = taskmodel.StatusHold, taskmodel.StatusInProgress
	r.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, r.work.ID.Hex(), time.Duration(0), "").RunAndReturn(func(context.Context, string, time.Duration, string) (*taskmodel.Task, error) {
		after := *r.work
		after.Status, after.HeldFrom = taskmodel.StatusTodo, ""
		after.Claim = &taskmodel.Claim{ActorID: r.caller.ID, ClaimedAt: utc.Now(), ExpiresAt: utc.Now().Add(time.Hour)}
		r.work.Status, r.work.HeldFrom, r.work.Claim = after.Status, "", after.Claim
		return &after, nil
	}).Once()
	r.updates(r.work, func(in *task.UpdateInput) bool {
		return in.Status != nil && *in.Status == taskmodel.StatusInProgress && in.WhileClaimed != nil
	}, func() {
		r.work.Status, r.work.HeldFrom = taskmodel.StatusInProgress, ""
	})

	assert.Contains(t, r.serve().must("claim_task", map[string]any{"task_key": "WORK-1"}), `"status":"in_progress"`)
}

// The hold ends into todo between the claim and the start: the start still writes.
func TestClaimTask_TheHoldEndsBeforeTheStart(t *testing.T) {
	r := newRig(t)
	r.work.Status, r.work.HeldFrom = taskmodel.StatusHold, taskmodel.StatusTodo
	r.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, r.work.ID.Hex(), time.Duration(0), "").RunAndReturn(func(context.Context, string, time.Duration, string) (*taskmodel.Task, error) {
		r.work.Claim = &taskmodel.Claim{ActorID: r.caller.ID, ClaimedAt: utc.Now(), ExpiresAt: utc.Now().Add(time.Hour)}
		claimed := *r.work
		r.work.Status, r.work.HeldFrom = taskmodel.StatusTodo, ""
		return &claimed, nil
	}).Once()
	r.updates(r.work, func(in *task.UpdateInput) bool { return in.WhileClaimed != nil }, nil)

	r.serve().must("claim_task", map[string]any{"task_key": "WORK-1"})
}
