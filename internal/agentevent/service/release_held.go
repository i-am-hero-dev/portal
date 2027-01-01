package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// heldBy returns the tasks that the session holds now, of those it was bound to
// and of asked: the claim is live and its own, and no other session was bound to
// the task since.
func (s *Service) heldBy(ctx context.Context, row *model.Session, sessionID string, ivs []model.Interval, asked bson.ObjectID, now time.Time) (map[bson.ObjectID]*taskmodel.Task, error) {
	if s.cfg.Claims == nil {
		return nil, nil
	}
	ids, seen := []bson.ObjectID{asked}, map[bson.ObjectID]bool{asked: true}
	for i := range ivs {
		if id := ivs[i].TaskID; !seen[id] {
			ids, seen[id] = append(ids, id), true
		}
	}
	tasks, err := s.cfg.Claims.ByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the claims of the session's tasks: %w", err)
	}
	held := map[bson.ObjectID]*taskmodel.Task{}
	ids = ids[:0]
	for _, t := range tasks {
		_, bound := boundSince(ivs, t.ID)
		if t.Claim.ActiveAt(now) && isClaimOf(ctx, row, sessionID, t.Claim, bound) {
			held[t.ID], ids = t, append(ids, t.ID)
		}
	}
	if len(held) == 0 || s.cfg.Intervals == nil {
		return held, nil
	}
	all, err := s.cfg.Intervals.IntervalsForTasks(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read who else was bound to the session's tasks: %w", err)
	}
	for i := range all {
		since, bound := boundSince(ivs, all[i].TaskID)
		if bound && all[i].SessionID != sessionID && all[i].From.After(since) {
			delete(held, all[i].TaskID)
		}
	}
	return held, nil
}

// letGo reports whether the claim of the task is gone, as a release leaves it. One that ran out,
// or a task that the caller may not see, says nothing: the session may still be on it.
func (s *Service) letGo(ctx context.Context, taskID bson.ObjectID) (bool, error) {
	if s.cfg.Claims == nil {
		return false, nil
	}
	tasks, err := s.cfg.Claims.ByIDs(ctx, []bson.ObjectID{taskID})
	if err != nil {
		return false, fmt.Errorf("read the claim of a task: %w", err)
	}
	for _, t := range tasks {
		if t.ID == taskID {
			return t.Claim == nil, nil
		}
	}
	return false, nil
}

// isClaimOf: a claim without a session name is of the last session bound to the
// task, which only the intervals tell.
func isClaimOf(ctx context.Context, row *model.Session, sessionID string, c *taskmodel.Claim, bound bool) bool {
	_, name, named := strings.Cut(c.ActorID, "#")
	if !named {
		return bound && c.HeldFor(mg.OwnerOf(ctx), tenant.Get(ctx))
	}
	caller := actor.FromContext(ctx, "").ID
	return name == sessionID || row != nil && row.Holds(c.ActorID) || strings.Contains(caller, "#") && actor.Holds(caller, c.ActorID)
}

// boundSince is when the newest claim of the task bound the session. An interval
// that was opened again has the claim id of the first one.
func boundSince(ivs []model.Interval, taskID bson.ObjectID) (time.Time, bool) {
	last := newestOf(ivs, taskID)
	if last == nil {
		return time.Time{}, false
	}
	since := last.From
	for i := range ivs {
		iv := &ivs[i]
		if iv.TaskID == taskID && iv.BindID != nil && last.BindID != nil && *iv.BindID == *last.BindID && iv.From.Before(since) {
			since = iv.From
		}
	}
	return since, true
}

// newestOf goes by the claim first: an interval that was opened again starts late.
func newestOf(ivs []model.Interval, taskID bson.ObjectID) (last *model.Interval) {
	for i := range ivs {
		iv := &ivs[i]
		if iv.TaskID != taskID || last != nil && model.NewerClaim(last.BindID, iv.BindID) {
			continue
		}
		if last == nil || model.NewerClaim(iv.BindID, last.BindID) || !iv.From.Before(last.From) {
			last = iv
		}
	}
	return last
}

// lastClaimed is the held task whose claim is the newest one, nil when the
// session was bound to none of them.
func lastClaimed(held map[bson.ObjectID]*taskmodel.Task, ivs []model.Interval) *model.Binding {
	var best *taskmodel.Task
	var of *model.Interval
	for id, t := range held {
		iv := newestOf(ivs, id)
		if iv != nil && (best == nil || t.Claim.ClaimedAt.After(best.Claim.ClaimedAt)) {
			best, of = t, iv
		}
	}
	if of == nil {
		return nil
	}
	return of.Binding()
}
