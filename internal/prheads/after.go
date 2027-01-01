package prheads

import (
	"context"
	"errors"
	"maps"
	"slices"

	"go.temporal.io/sdk/activity"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	evmodel "iamhero.dev/internal/event/model"
	livepage "iamhero.dev/internal/live"
	"iamhero.dev/pkg/tenant"
)

// unlabel takes the label of the checks off each pull request in due, which has the
// count of head changes it is done for. It is the last step and marks only what worked:
// the next try of the activity does the rest and tells nobody anything twice.
func (a *Activity) unlabel(ctx context.Context, rec *model.Delivery, repo string, due map[int]int) error {
	var failed error
	for _, n := range slices.Sorted(maps.Keys(due)) {
		if err := a.Unlabel(ctx, rec.TaskID, repo, n); err != nil {
			failed = errors.Join(failed, err)
			delete(due, n)
		}
	}
	if len(due) == 0 {
		return failed
	}
	_, _, err := delivery.Change(ctx, a.Records, rec, func(d *model.Delivery) bool {
		return d.LabelOff(repo, due)
	})
	return errors.Join(failed, err)
}

// announce has the open pages of the task show the record. A page that missed it
// catches up on its next refresh.
func (a *Activity) announce(ctx context.Context, d *model.Delivery) {
	if a.Publisher == nil {
		return
	}
	evt, err := evmodel.NewEvent(livepage.DeliveryChangedTopic, tenant.Get(ctx), "delivery-heads", map[string]string{"taskID": d.TaskID.Hex()})
	if err == nil {
		err = a.Publisher.Publish(ctx, evt)
	}
	if err != nil {
		activity.GetLogger(ctx).Warn("prheads: could not announce a change", "task", d.TaskKey, "error", err)
	}
}
