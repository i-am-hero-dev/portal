package web

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
)

// heldMerges lists tasks with a PR the tier gates are holding: the newest
// auto-merge entry of a still open PR says "held by the tier".
func (h *Handler) heldMerges(ctx context.Context, tasks []*taskmodel.Task) []OwnerWait {
	if h.deliveries == nil || len(tasks) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0, len(tasks))
	for _, t := range tasks {
		ids = append(ids, t.ID)
	}
	recs, err := h.deliveries.ByTasks(ctx, ids)
	if err != nil {
		logctx.L(ctx, h.log).Warn("delivery records for the waiting block", zap.Error(err))
		return nil
	}
	var rows []OwnerWait
	for _, t := range tasks {
		rec := recs[t.ID]
		if rec == nil {
			continue
		}
		if e := heldEntry(rec); e != nil {
			why := clip(strings.TrimPrefix(strings.TrimPrefix(e.Reason, tasktier.HoldPrefix), ": "))
			rows = append(rows, one(t.Key, t.Title, WaitMergeHeld, "Auto-merge is held: "+why+". Merge the PR yourself, change the task's tier, or send it back.", e.At))
		}
	}
	return rows
}

// heldEntry is the newest auto-merge entry that is a tier hold of a PR that
// is still open, nil when none. A PR whose newest entry is anything else
// (merged, checks failed, another reason) is not held by the tier any more.
func heldEntry(rec *deliverymodel.Delivery) *deliverymodel.AutoMerge {
	var held *deliverymodel.AutoMerge
	for i := range rec.AutoMerges {
		e := &rec.AutoMerges[i]
		if !prOpen(rec, e.Repo, e.Number) || newerEntryOfSamePR(rec, e) {
			continue
		}
		if e.Outcome == deliverymodel.AutoMergeNotMerged && tasktier.IsTierHold(e.Reason) && (held == nil || e.At.After(held.At)) {
			held = e
		}
	}
	return held
}

// newerEntryOfSamePR: another entry of the same PR was written later.
func newerEntryOfSamePR(rec *deliverymodel.Delivery, e *deliverymodel.AutoMerge) bool {
	for i := range rec.AutoMerges {
		o := &rec.AutoMerges[i]
		if o.Repo == e.Repo && o.Number == e.Number && o.At.After(e.At) {
			return true
		}
	}
	return false
}

func prOpen(rec *deliverymodel.Delivery, repo string, number int) bool {
	for i := range rec.PRs {
		if p := &rec.PRs[i]; p.Repo == repo && p.Number == number {
			return p.State != deliverymodel.PRClosed && p.State != deliverymodel.PRMerged
		}
	}
	return false
}
