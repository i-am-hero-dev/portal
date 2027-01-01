package storage

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// notMerged is what the auto-merge says of a head it did not merge.
var notMerged = map[string]model.EventKind{
	deliverymodel.AutoMergeConflict:    model.EventConflict,
	deliverymodel.AutoMergeCheckFailed: model.EventPullFailed,
	deliverymodel.AutoMergeNotMerged:   model.EventNotMerged,
}

// ofMerges: pull requests that were merged, and those that iamhero did not merge. One
// that is blocked is told only when its head has the ok: before that its review comes.
func (e *Events) ofMerges(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	recs, err := find[deliverymodel.Delivery](ctx, e.deliveries, bson.D{{Key: fieldProject, Value: q.ProjectID}, {Key: "updatedAt", Value: bson.D{{Key: opGte, Value: q.Since}}}}, fieldTask, fieldTaskKey, "prs", "commits", "autoMerges")
	if err != nil {
		return nil, err
	}
	var out []model.Event
	var blocked []taskmodel.Task
	for i := range recs {
		d := &recs[i]
		_, all := d.AllMerged()
		for j := range d.PRs {
			if p := &d.PRs[j]; p.State == deliverymodel.PRMerged && !p.Fork && inside(q, p.At) {
				out = append(out, model.Event{Kind: model.EventMerged, At: p.At, TaskKey: d.TaskKey, Pull: pullName(p), Leaves: all})
			}
		}
		for _, p := range d.OpenPRs() {
			a := lastLook(d, p)
			if a == nil || !inside(q, a.SaidAt()) || notMerged[a.Outcome] == "" {
				continue
			}
			ev := model.Event{Kind: notMerged[a.Outcome], At: a.SaidAt(), TaskKey: d.TaskKey, Pull: pullName(p), Detail: reason(a)}
			if ev.Detail == deliverymodel.SessionMerges || ev.Detail == deliverymodel.OwnerMergesWait {
				if p.Hold() != nil { // put on it after that look
					continue
				}
				ev.SHA = a.SHA
			}
			out = append(out, ev)
			blocked = append(blocked, taskmodel.Task{ID: d.TaskID, Key: d.TaskKey})
		}
	}
	bare, _, _, err := e.withoutOK(ctx, blocked, func(*taskmodel.Task) bool { return false })
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out, func(ev model.Event) bool { return ev.Kind == model.EventNotMerged && bare[ev.TaskKey] }), nil
}

// reason is why the auto-merge did not merge, "" when it cannot stand in the message.
// The files of a merge that is left to others have any names: they are left to the comment.
func reason(a *deliverymodel.AutoMerge) string {
	for _, known := range []string{deliverymodel.OwnerMergesWait, deliverymodel.SessionMerges} {
		if strings.HasPrefix(a.Reason, known) {
			return known
		}
	}
	return model.Plain(a.Reason)
}

func pullName(p *deliverymodel.PR) string {
	return (&taskmodel.PullRef{Repo: p.Repo, Number: p.Number}).String()
}

// lastLook is what the auto-merge said of the head that p has now, nil for nothing.
func lastLook(d *deliverymodel.Delivery, p *deliverymodel.PR) *deliverymodel.AutoMerge {
	return d.FindAutoMerge(strings.ToLower(p.Repo), p.Number, p.HeadSHA)
}

// pullsOf are the records of the tasks: open of those with an open pull request,
// merged of those whose last one is merged.
func (e *Events) pullsOf(ctx context.Context, tasks []taskmodel.Task) (open, merged map[bson.ObjectID]*deliverymodel.Delivery, err error) {
	ids := make([]bson.ObjectID, len(tasks))
	for i := range tasks {
		ids[i] = tasks[i].ID
	}
	recs, err := find[deliverymodel.Delivery](ctx, e.deliveries, bson.D{{Key: fieldTask, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "prs.0", Value: bson.D{{Key: opExists, Value: true}}}}, fieldTask, fieldTaskKey, "prs", "commits", "deploys", "autoMerges")
	open, merged = map[bson.ObjectID]*deliverymodel.Delivery{}, map[bson.ObjectID]*deliverymodel.Delivery{}
	for i := range recs {
		if len(recs[i].OpenPRs()) > 0 {
			open[recs[i].TaskID] = &recs[i]
		} else if _, all := recs[i].AllMerged(); all || recs[i].AwaitsDeploy() {
			merged[recs[i].TaskID] = &recs[i]
		}
	}
	return open, merged, err
}

// checkLeft: a production scenario has not passed, or not since the merges of the task
// came to production. d is nil for a task without a merged pull request.
func checkLeft(d *deliverymodel.Delivery, t *taskmodel.Task) bool {
	if t.NeedsProdCheck() {
		return true
	}
	if d == nil {
		return false
	}
	return len(t.UncheckedSince(d.CheckedFrom())) > 0
}

// notChecked says why the production checks of a merged task did not run, and since
// when: they start by the deploy marker, which may not come for a repo, or by a start
// that failed, and one that was added or edited after that by nobody. "" while there is
// time for them, and when each ran.
func notChecked(d *deliverymodel.Delivery, t *taskmodel.Task, now time.Time) (missing string, since time.Time) {
	if d == nil || !checkLeft(d, t) {
		return "", time.Time{}
	}
	from, deployed := d.CheckedFrom()
	if !deployed {
		if due := d.MarkerDue(); due.Before(now) {
			return "a production check: no deploy marker has the merge for a day; send the marker when it is on production, which starts the check, or the owner accepts the scenario", due
		}
		return "", time.Time{}
	}
	late, since := notStarted(t, from, now)
	if len(late) == 0 {
		return "", time.Time{}
	}
	return "a production check: it did not start though the merge is on production, run it for " + strings.Join(firstIDs(late), ", "), since
}

// notStarted names the production scenarios that still need a check, have none since from
// and had the time for one, and since when the last of them is late. Each is looked at for
// itself: the check of another one says nothing about it.
func notStarted(t *taskmodel.Task, from, now time.Time) (ids []string, since time.Time) {
	for i := range t.Scenarios {
		sc := &t.Scenarios[i]
		v, c := t.VerdictOf(sc.ID), t.ProdCheckOf(sc.ID)
		switch {
		case sc.Tag != "prod", v != nil && v.Verdict == taskmodel.VerdictAccepted:
			continue
		case c != nil && (!c.At.Before(from) || v != nil && c.Pass): // a rejected one that passed needs no other, as in checkLeft
			continue
		}
		start := from
		if sc.UpdatedAt.After(start) {
			start = sc.UpdatedAt
		}
		if !start.Before(now.Add(-patience)) {
			continue
		}
		ids = append(ids, sc.ID)
		if late := start.Add(patience); late.After(since) {
			since = late
		}
	}
	return ids, since
}

// maxChecksRun is longer than a check takes with its wait for a machine. A card that says "waits"
// for longer is of a hanging check or of a lost event, and a session has to look.
const maxChecksRun = 2 * time.Hour

// checksRun: the last look at each open pull request without a hold found checks without a
// result on its head, nothing that holds the merge and no review or scenario that it waits for:
// a missing one keeps checks that a label starts from starting. No session can do anything then.
func checksRun(d *deliverymodel.Delivery, now time.Time) bool {
	runs := false
	for _, p := range d.OpenPRs() {
		if p.Hold() != nil {
			continue
		}
		g := p.GateNow()
		if g == nil || g.At.Before(now.Add(-maxChecksRun)) || !onlyChecksWait(g) {
			return false
		}
		runs = true
	}
	return runs
}

func onlyChecksWait(g *deliverymodel.MergeGate) bool {
	checks := false
	for i := range g.Checks {
		switch c := &g.Checks[i]; {
		case c.State == deliverymodel.GateHolds:
			return false
		case c.State != deliverymodel.GateWaits:
		case c.Name == deliverymodel.GateCI:
			checks = true
		case c.Name != deliverymodel.GatePull:
			return false
		}
	}
	return checks
}

// mergeStands says which open pull requests of a task with its ok are not merged and
// why, and since when nothing happened to them. A pull request that the owner holds
// waits for them and is left out; "" when that is all.
func mergeStands(d *deliverymodel.Delivery) (missing string, since time.Time) {
	var names []string
	for _, p := range d.OpenPRs() {
		if p.At.After(since) {
			since = p.At
		}
		if p.Hold() != nil {
			continue
		}
		name := pullName(p)
		if a := lastLook(d, p); a != nil {
			if at := a.SaidAt(); at.After(since) {
				since = at
			}
			if why := reason(a); why != "" {
				name += " (at the last look: '" + why + "')"
			}
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return "", since
	}
	return "the merge of pull request " + strings.Join(names, " and "), since
}
