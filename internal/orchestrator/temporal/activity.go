package temporal

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	sdktemporal "go.temporal.io/sdk/temporal"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Waker looks at one project and starts a run when there is a reason.
type Waker interface {
	Wake(ctx context.Context, projectID bson.ObjectID, unsent []orchestrator.BudgetNotice) (service.Next, error)
}

// Activity runs a Waker for the workflow.
type Activity struct {
	Waker Waker
	Now   func() time.Time // nil: utc.Now
}

// Look looks at the project once.
func (a *Activity) Look(ctx context.Context, in Input) (Next, error) {
	id, err := bson.ObjectIDFromHex(in.ProjectID)
	if err != nil || in.TenantID == "" {
		return Next{}, sdktemporal.NewNonRetryableApplicationError("bad project to look at", "BadInput", err)
	}
	next, err := a.Waker.Wake(tenant.Set(ctx, in.TenantID), id, in.Unsent)
	if err != nil {
		return Next{}, err
	}
	now := utc.Now
	if a.Now != nil {
		now = a.Now
	}
	return Next{Over: next.Over, Wait: max(next.At.Sub(now()), time.Second), Unsent: next.Unsent}, nil
}
