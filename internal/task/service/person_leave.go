package service

import (
	"context"
	"errors"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// LetGo takes a person who left the tenant in ctx off its tasks: their claims
// and those of their agents are released, and they are nobody's assignee. The
// tasks stay as they are. After an error calling again goes on.
func (s *TaskService) LetGo(ctx context.Context, person string) (released, unassigned int, err error) {
	st, ok := s.storage.(task.PersonTasks)
	if !ok {
		return 0, 0, errors.New("task storage cannot find the tasks of a person")
	}
	tenantID, now := tenant.MustGet(ctx), utc.Now()
	who := actor.Actor{ID: "tenants", Type: actor.TypeSystem, Name: "iamhero"}
	held, err := st.ClaimedFor(ctx, person, now)
	if err != nil {
		return 0, 0, err
	}
	for _, t := range held {
		// Only this very claim: another member may have the task by now.
		err = s.storage.ClearClaimExact(ctx, t.ID, t.Claim.ActorID, t.Claim.ClaimedAt)
		if errors.Is(err, task.ErrClaimNotHeld) || errors.Is(err, task.ErrTaskNotFound) {
			continue
		}
		if err != nil {
			return released, 0, err
		}
		released++
		s.afterRelease(ctx, t.ID, tenantID, t, who, now)
	}
	mine, err := st.AssignedTo(ctx, person)
	if err != nil {
		return released, 0, err
	}
	for _, t := range mine {
		ok, uerr := st.Unassign(ctx, t.ID, person)
		if uerr != nil {
			return released, unassigned, uerr
		}
		if !ok {
			continue
		}
		unassigned++
		if cur, ferr := s.storage.FindByID(ctx, t.ID); ferr == nil { // a deleted task is on no page
			s.publishEvent(ctx, "task.updated", tenantID, cur, "head")
		}
	}
	return released, unassigned, nil
}
