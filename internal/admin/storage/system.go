package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/admin/model"
	rmodel "iamhero.dev/internal/runner/model"
)

// RunnerCounts counts paired (not revoked) runners of every account and, of
// those, the ones that called the hub within the online window ending at now.
func (m *Mongo) RunnerCounts(ctx context.Context, now time.Time) (model.RunnerCounts, error) {
	var out model.RunnerCounts
	paired, err := m.runners.CountDocuments(ctx, and(notSet("revokedAt")))
	if err != nil {
		return out, fmt.Errorf("admin system: count runners: %w", err)
	}
	online, err := m.runners.CountDocuments(ctx, and(notSet("revokedAt"), since("lastSeenAt", now.Add(-rmodel.OnlineWindow))))
	if err != nil {
		return out, fmt.Errorf("admin system: count online runners: %w", err)
	}
	return model.RunnerCounts{Paired: paired, Online: online}, nil
}

// FailedRuns counts agent runs that are in the failed state and were last
// changed at or after from (a run stops changing once it has failed, so the
// last change is when it failed).
func (m *Mongo) FailedRuns(ctx context.Context, from time.Time) (int64, error) {
	n, err := m.runs.CountDocuments(ctx, and(bson.E{Key: "state", Value: rmodel.RunFailed}, since("updatedAt", from)))
	if err != nil {
		return 0, fmt.Errorf("admin system: count failed runs: %w", err)
	}
	return n, nil
}
