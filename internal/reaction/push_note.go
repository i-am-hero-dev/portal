package reaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// PushNote notes a push to the pull request of a task in review as soon as GitHub tells of
// it, before Next reads the new commit: until the commit is planned, the tests of the one
// before it count no more. The look at the end of its wait starts the plan, see HeadMoved. When
// that never comes, Sweeper does.
type PushNote struct {
	Next    delivery.LiveHeads
	Records interface {
		Find(ctx context.Context, taskID bson.ObjectID) (*deliverymodel.Delivery, error)
	}
	Tasks interface {
		FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	}
	// Ask is Starter.Ask.
	Ask func(ctx context.Context, tenantID string, taskID bson.ObjectID, input string) (int64, error)
}

var _ delivery.LiveHeads = (*PushNote)(nil)

// Read implements delivery.LiveHeads.
func (n *PushNote) Read(ctx context.Context, taskID bson.ObjectID, repo string) error {
	if n.Ask == nil { // nobody plans tests
		return n.Next.Read(ctx, taskID, repo)
	}
	return errors.Join(n.note(ctx, taskID, repo), n.Next.Read(ctx, taskID, repo))
}

func (n *PushNote) note(ctx context.Context, taskID bson.ObjectID, repo string) error {
	rec, err := n.Records.Find(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	pushed := false
	for _, p := range rec.UnmergedIn(repo) {
		pushed = pushed || p.State == deliverymodel.PROpen && p.HeadUntold()
	}
	if !pushed {
		return nil
	}
	t, err := n.Tasks.FindByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	if t.WorkStatus() != taskmodel.StatusReview {
		return nil
	}
	tid := tenant.MustGet(ctx)
	input, err := json.Marshal(PlanInput{TenantID: tid, TaskID: taskID.Hex(), Person: tid})
	if err != nil {
		return fmt.Errorf("write down the plan of a push: %w", err)
	}
	if _, err = n.Ask(ctx, tid, taskID, string(input)); err != nil {
		return fmt.Errorf("note a push: %w", err)
	}
	return nil
}
