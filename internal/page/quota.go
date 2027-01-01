package page

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// WithEntitlements makes every new page count against the plan's storage cap,
// the same cap attachments count against: one account, one number of bytes.
// Without it only MaxSize, MaxPerTask and MaxPublic limit a page.
func (s *Service) WithEntitlements(c entitlements.Checker) *Service {
	s.plan = c
	return s
}

// checkPlan refuses a page that would take the tenant past its storage cap.
// The refusal is the plan's own message: it says the cap, what is used and
// what to do, and it is what the agent's upload gets back.
func (s *Service) checkPlan(ctx context.Context, size int64) error {
	if s.plan == nil {
		return nil
	}
	return s.plan.CheckStorage(ctx, size)
}

// StorageUsed sums the size of the pages of these tenants (those of one owner,
// who has one storage cap), task pages and
// public pages alike (the record carries the size whether the bytes sit in R2
// or in MongoDB), every kept version included.
func (s *Service) StorageUsed(ctx context.Context, tenantIDs []string) (int64, error) {
	cur, err := s.coll.Aggregate(ctx, bson.A{
		bson.D{{Key: "$match", Value: bson.D{{Key: "tenantID", Value: bson.D{{Key: "$in", Value: tenantIDs}}}}}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: nil}, {Key: "bytes", Value: bson.D{{Key: "$sum", Value: bson.D{{Key: "$add", Value: bson.A{"$size", bson.D{{Key: "$sum", Value: "$versions.size"}}}}}}}}}}},
	})
	if err != nil {
		return 0, fmt.Errorf("sum page sizes: %w", err)
	}
	var out []struct {
		Bytes int64 `bson:"bytes"`
	}
	if err := cur.All(ctx, &out); err != nil {
		return 0, fmt.Errorf("decode page sizes: %w", err)
	}
	if len(out) == 0 {
		return 0, nil
	}
	return out[0].Bytes, nil
}

// Upload brake: one person may publish this many pages per window, task and
// public pages together, in all their tenants. Deleting a page does not give the count back, so a
// loop of upload and delete cannot fill storage with abuse faster than this.
const (
	UploadsPerWindow = 20
	UploadWindow     = time.Hour
)

// WithLimiter turns on the per-person upload brake.
func (s *Service) WithLimiter(l entitlements.RateLimiter) *Service {
	s.limiter = l
	return s
}

// admit decides whether the account may publish now: not switched off by the
// owner (takedown.go) and not over the upload brake. It runs last, after the
// cheap caps, because it spends one count of the brake.
func (s *Service) admit(ctx context.Context, tenantID string) error {
	off, err := s.accountOff(ctx, tenantID)
	if err != nil {
		return err
	}
	if off {
		return ErrAccountDisabled
	}
	if s.limiter == nil {
		return nil
	}
	ok, wait, err := s.limiter.Allow(ctx, "pages:"+actor.OwnerOr(ctx, tenantID), UploadsPerWindow, UploadWindow)
	if err != nil {
		return fmt.Errorf("page upload limit: %w", err)
	}
	if !ok {
		return errx.RateLimited(fmt.Sprintf("too many pages published: at most %d an hour per person; try again in %d minutes", UploadsPerWindow, int(wait.Minutes())+1))
	}
	return nil
}
