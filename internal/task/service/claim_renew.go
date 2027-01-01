// Package service — claim_renew.go keeps a claim alive on behalf of a hooked
// Claude Code session, so the agent does not have to call claim_task again.
package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// RenewClaimFromSession extends the task's active claim to now + lease, where
// lease is the TTL the claim was taken with (DefaultClaimTTL when unknown,
// capped at maxClaimTTL). Called when a hook event arrives from a session
// bound to the task, so there is no actor check: the binding is the proof.
//
// It never creates a claim: an unclaimed or expired task stays as it is (a
// lapsed claim may already be someone else's business). To avoid a write per
// hook event it skips while the claim still has at least lease/2 left. The
// storage filter makes the extension monotonic: the expiry only moves forward.
func (s *TaskService) RenewClaimFromSession(ctx context.Context, taskID string) (bool, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return false, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return false, err
	}
	now := utc.Now()
	if !t.Claim.ActiveAt(now) {
		return false, nil
	}
	lease := DefaultClaimTTL
	if t.Claim.TTLSeconds > 0 {
		lease = time.Duration(t.Claim.TTLSeconds) * time.Second
	}
	lease = min(lease, maxClaimTTL)
	if !t.Claim.ExpiresAt.Before(now.Add(lease / 2)) {
		return false, nil // throttle: plenty of lease left
	}
	ok, err := s.storage.RenewClaim(ctx, oid, now, now.Add(lease))
	if err != nil {
		return false, err
	}
	if ok {
		logctx.L(ctx, s.log).Debug("claim renewed from session", zap.String("key", t.Key), zap.Duration("lease", lease))
	}
	return ok, nil
}
