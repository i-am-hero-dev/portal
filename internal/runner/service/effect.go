package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// admitEffect serializes admission against lease expiry immediately before
// a write outside agent_runs. A keeper renews in that same conditional write.
// Bound downstream work to less than the renewed heartbeat window. External
// services may still finish a request already accepted before cancellation.
func admitEffect(ctx context.Context, store runner.RunStorage, r *model.Run) (context.Context, context.CancelFunc, error) {
	if r.LeaseEpoch == 0 {
		return ctx, func() {}, nil
	}
	now := utc.Now()
	key := "lastEffectAt"
	if r.KeeperSession && r.State != model.RunExited {
		key = "lastBeatAt"
	}
	effect, cancel := context.WithDeadline(ctx, now.Add(model.ReadoptionTimeout-10*time.Second))
	if current, err := store.UpdateByRunner(effect, r.TenantID, r.ID, *r.RunnerID, bson.D{{Key: key, Value: now}}); err != nil {
		cancel()
		return ctx, nil, err
	} else if err = deliveryAllowed(effect, store, current); err != nil {
		cancel()
		return ctx, nil, err
	}
	return effect, cancel, nil
}
