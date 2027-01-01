package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ReleaseHeldBy clears the claim only when it is active and held by the actor
// id holderID at this moment. The clear itself is conditioned on the exact
// claim that was checked (holder and ClaimedAt), so a claim taken by another
// session between the check and the write is left alone. A session row can
// outlive its claim; the claim is the authority, not the row.
func (s *TaskService) ReleaseHeldBy(ctx context.Context, taskID, holderID string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	if holderID == "" {
		return nil, errx.Validation("the holder is required")
	}
	tenantID := tenant.MustGet(ctx)
	who := actor.FromContext(ctx, tenantID)
	before, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	now := utc.Now()
	if !before.Claim.ActiveAt(now) || before.Claim.ActorID != holderID {
		return nil, claimNotHeldError(before, now)
	}
	if err = s.storage.ClearClaimExact(ctx, oid, before.Claim.ActorID, before.Claim.ClaimedAt); err != nil {
		return nil, err
	}
	s.afterRelease(ctx, oid, tenantID, before, who, now)
	return s.storage.FindByID(ctx, oid)
}
