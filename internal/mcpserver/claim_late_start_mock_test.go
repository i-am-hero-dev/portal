package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Something newer than the claim stands when the start reads the task: nothing is written.
func TestClaimTask_TheStartIsTooLate(t *testing.T) {
	later := utc.Now().Add(24 * time.Hour)
	for name, change := range map[string]func(*taskmodel.Task){
		"cancelled":      func(k *taskmodel.Task) { k.Status = taskmodel.StatusCancelled },
		"handed over":    func(k *taskmodel.Task) { k.Status = taskmodel.StatusReview },
		"put on hold":    func(k *taskmodel.Task) { k.Status, k.HeldFrom = taskmodel.StatusHold, taskmodel.StatusTodo },
		"parked":         func(k *taskmodel.Task) { k.Status = taskmodel.StatusSomeday },
		"moved and back": func(k *taskmodel.Task) { k.StatusHistory = []taskmodel.StatusChange{{}, {}} },
		"deferred":       func(k *taskmodel.Task) { k.DeferUntil = &later },
		"released":       func(k *taskmodel.Task) { k.Claim = nil },
		"taken by other": func(k *taskmodel.Task) {
			k.Claim = &taskmodel.Claim{ActorID: "other", ClaimedAt: later, ExpiresAt: later}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.work.Status = taskmodel.StatusTodo
			r.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, r.work.ID.Hex(), time.Duration(0), "").RunAndReturn(
				func(context.Context, string, time.Duration, string) (*taskmodel.Task, error) {
					r.work.Claim = &taskmodel.Claim{ActorID: r.caller.ID, ClaimedAt: utc.Now(), ExpiresAt: later}
					claimed := *r.work
					change(r.work) // before the start writes
					return &claimed, nil
				}).Once()

			r.serve().must("claim_task", map[string]any{"task_key": "WORK-1"}) // an Update would fail the mock
		})
	}
}
