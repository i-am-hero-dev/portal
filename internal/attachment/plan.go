package attachment

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/entitlements"
)

// WithEntitlements makes every new file count against the plan's storage cap
// (HERO-260). Without it nothing is limited but MaxSize and MaxPerTask.
func (s *Service) WithEntitlements(c entitlements.Checker) *Service {
	s.plan = c
	return s
}

// checkPlan refuses a file that would take the tenant past its storage cap.
func (s *Service) checkPlan(ctx context.Context, size int) error {
	if s.plan == nil {
		return nil
	}
	return s.plan.CheckStorage(ctx, int64(size))
}

// StorageUsed sums the size of the attachments of these tenants (those of one
// owner, who has one storage cap), bytes in R2
// and bytes in MongoDB alike (the record carries the size either way). The
// (tenantID, size) index covers the sum, so no file bytes are read.
func (s *Service) StorageUsed(ctx context.Context, tenantIDs []string) (int64, error) {
	cur, err := s.coll.Aggregate(ctx, bson.A{
		bson.D{{Key: "$match", Value: bson.D{{Key: "tenantID", Value: bson.D{{Key: "$in", Value: tenantIDs}}}}}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: nil}, {Key: "bytes", Value: bson.D{{Key: "$sum", Value: "$size"}}}}}},
	})
	if err != nil {
		return 0, fmt.Errorf("sum attachment sizes: %w", err)
	}
	var out []struct {
		Bytes int64 `bson:"bytes"`
	}
	if err := cur.All(ctx, &out); err != nil {
		return 0, fmt.Errorf("decode attachment sizes: %w", err)
	}
	if len(out) == 0 {
		return 0, nil
	}
	return out[0].Bytes, nil
}
