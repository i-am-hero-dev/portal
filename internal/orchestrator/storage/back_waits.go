package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// waitFields are the fields of a task that backsThatWait needs.
var waitFields = []string{"status", "heldFrom", "statusHistory", "heldPassed"}

// backsThatWait returns the tasks in progress whose newest verdict is a back that waits
// for a deploy or for the end of a measurement, by the rule that puts them on hold. The
// hub does that a moment after the verdict, or at its next start, so the status alone
// would show them as work until then.
func (e *Events) backsThatWait(ctx context.Context, tasks []*taskmodel.Task, at time.Time) (map[bson.ObjectID]bool, error) {
	var ids []bson.ObjectID
	of := map[bson.ObjectID]*taskmodel.Task{}
	for _, t := range tasks {
		if t.MayWaitForBack() {
			ids, of[t.ID] = append(ids, t.ID), t
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := e.reviewsAndReports(ctx, ids)
	if err != nil {
		return nil, err
	}
	said := map[bson.ObjectID][]*taskmodel.Comment{}
	for i := range rows {
		said[rows[i].TaskID] = append(said[rows[i].TaskID], &rows[i])
	}
	out, deploys := map[bson.ObjectID]bool{}, map[bson.ObjectID]string{}
	for id, t := range of {
		w := t.BackWaits(said[id], at)
		switch {
		case w == nil || t.Passed(w):
		case w.Kind == taskmodel.HeldDeploy:
			deploys[id] = w.Ref
		default:
			out[id] = true
		}
	}
	return out, e.notLive(ctx, deploys, out)
}

// notLive adds the tasks whose commit the delivery record knows and that is not on
// production yet. One that it does not know holds nothing.
func (e *Events) notLive(ctx context.Context, deploys map[bson.ObjectID]string, out map[bson.ObjectID]bool) error {
	if len(deploys) == 0 {
		return nil
	}
	ids := make(bson.A, 0, len(deploys))
	for id := range deploys {
		ids = append(ids, id)
	}
	recs, err := find[deliverymodel.Delivery](ctx, e.deliveries, bson.D{{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}})
	for i := range recs {
		if live, known := recs[i].CommitLive(deploys[recs[i].TaskID]); known && !live {
			out[recs[i].TaskID] = true
		}
	}
	return err
}

// deployed puts into ready when the wait of a back for a deploy was over, if that is later:
// the commit came to production, or the date of the wait came first. The hold log does not
// always say it: when the hub reads the change only after the deploy, it puts nothing on
// hold. The tasks wait for nothing now.
func (e *Events) deployed(ctx context.Context, tasks []*taskmodel.Task, verdicts map[bson.ObjectID]*taskmodel.Comment, ready map[bson.ObjectID]time.Time) error {
	waits, ids := map[bson.ObjectID]*taskmodel.HeldReason{}, bson.A{}
	for _, t := range tasks {
		v := verdicts[t.ID]
		if v == nil || !t.MayWaitForBack() {
			continue
		}
		// As it was at the verdict: one that somebody lifted had its end then.
		if w := t.BackWaits([]*taskmodel.Comment{v}, v.CreatedAt); w != nil && w.Kind == taskmodel.HeldDeploy && !t.Passed(w) {
			waits[t.ID], ids = w, append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	recs, err := find[deliverymodel.Delivery](ctx, e.deliveries, bson.D{{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}})
	for i := range recs {
		id := recs[i].TaskID
		at := recs[i].WaitOver(waits[id].Ref, waits[id].Until)
		if at.After(ready[id]) {
			ready[id] = at
		}
	}
	return err
}

// ofHolder are the events about who had a task: they ask the run to find somebody else.
var ofHolder = []model.EventKind{model.EventUntaken, model.EventDeclined, model.EventStuck, model.EventRunOver}

// withoutWaiting drops those of the tasks that are on hold or that a back lets wait: there
// is nobody to find until the wait is over. The verdict may be older than the query.
func (e *Events) withoutWaiting(ctx context.Context, q *orchestrator.EventQuery, events []model.Event) ([]model.Event, error) {
	keys := bson.A{}
	for i := range events {
		if slices.Contains(ofHolder, events[i].Kind) {
			keys = append(keys, events[i].TaskKey)
		}
	}
	if len(keys) == 0 {
		return events, nil
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "key", Value: bson.D{{Key: opIn, Value: keys}}}, {Key: fieldProject, Value: q.ProjectID}, {Key: "deletedAt", Value: nil}}, append([]string{"key"}, waitFields...)...)
	if err != nil {
		return nil, err
	}
	all := make([]*taskmodel.Task, len(tasks))
	for i := range tasks {
		all[i] = &tasks[i]
	}
	waiting, err := e.backsThatWait(ctx, all, q.Until)
	if err != nil {
		return nil, err
	}
	drop := map[string]bool{}
	for _, t := range all {
		drop[t.Key] = waiting[t.ID] || t.Status == taskmodel.StatusHold
	}
	return slices.DeleteFunc(events, func(ev model.Event) bool {
		return drop[ev.TaskKey] && slices.Contains(ofHolder, ev.Kind)
	}), nil
}

// untakenSince is when an assignment that ran out needs somebody: when it ran out, or the
// end of the hold in which it did.
func untakenSince(t *taskmodel.Task) time.Time {
	at := t.Assignment.ExpiresAt
	held := false
	for i := range t.HeldLog {
		h := &t.HeldLog[i]
		over := h.Ended || h.Lifted
		if over && held && h.At.After(at) {
			return h.At
		}
		held = !over && (held || !h.At.After(at))
	}
	return at
}
