package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Backs implements orchestrator.Events. A task whose author is not known is left out.
func (e *Events) Backs(ctx context.Context, taskIDs []bson.ObjectID, sessions []string, at time.Time) (map[bson.ObjectID]*model.Back, error) {
	out := map[bson.ObjectID]*model.Back{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	in := bson.D{{Key: opIn, Value: taskIDs}}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldID, Value: in}, {Key: "deletedAt", Value: nil}}, "status", "refusals", "heldFrom", "statusHistory")
	if err != nil {
		return nil, err
	}
	comments, err := e.reviewsAndReports(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	held, err := find[eventmodel.Interval](ctx, e.intervals, bson.D{{Key: fieldTask, Value: in}, noReview}, fieldTask, fieldSession, "from", "to")
	if err != nil {
		return nil, err
	}
	heads, err := e.openHeads(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	waits := map[bson.ObjectID]*sentBack{}
	var reporters []string
	for i := range tasks {
		t := &tasks[i]
		if taskmodel.IsClosed(t.Status) || taskmodel.IsParked(t.Status) || t.Status == taskmodel.StatusReview || t.Status == taskmodel.StatusHold {
			continue
		}
		if w := newSentBack(t, comments, heads[t.ID]); w != nil {
			waits[t.ID] = w
			reporters = append(reporters, w.handOver.AuthorID)
		}
	}
	if len(waits) == 0 {
		return out, nil
	}
	known, err := e.sessionsOfActors(ctx, reporters)
	if err != nil {
		return nil, err
	}
	var authors []string
	for i := range tasks {
		t := &tasks[i]
		w := waits[t.ID]
		if w == nil {
			continue
		}
		if id := w.author(held, known); id != "" {
			b := &model.Back{SessionID: id, At: w.at}
			b.Declined = refused(t, b) || leftSince(t, b, held)
			out[t.ID] = b
			authors = append(authors, id)
		}
	}
	if len(authors) == 0 {
		return out, nil
	}
	return out, e.addStates(ctx, out, authors, sessions, at)
}

// refused: the author gave the task back after the review. An assignment that ran out
// is no refusal: whether the author can take the task is then looked at again.
func refused(t *taskmodel.Task, b *model.Back) bool {
	return slices.ContainsFunc(t.Refusals, func(r taskmodel.Refusal) bool {
		return r.SessionID == b.SessionID && r.At.After(b.At)
	})
}

// leftSince: somebody took the task after the back, and the author does not hold it now.
func leftSince(t *taskmodel.Task, b *model.Back, held []eventmodel.Interval) bool {
	left := false
	for i := range held {
		iv := &held[i]
		if iv.TaskID != t.ID || !iv.From.After(b.At) {
			continue
		}
		if iv.SessionID == b.SessionID && iv.To == nil {
			return false
		}
		left = true
	}
	return left
}

func (e *Events) addStates(ctx context.Context, backs map[bson.ObjectID]*model.Back, authors, sessions []string, at time.Time) error {
	rows, err := e.sessionsOf(ctx, authors)
	if err != nil {
		return err
	}
	handed, err := e.handedTo(ctx, authors, at)
	if err != nil {
		return err
	}
	reviews, err := e.reviewsNow(ctx, authors, at)
	if err != nil {
		return err
	}
	for id, b := range backs {
		if gone(rows[b.SessionID], b.SessionID, sessions, at) {
			b.State = model.AuthorGone
			continue
		}
		// The task itself, handed to its author, does not make the author busy.
		others := slices.DeleteFunc(slices.Clone(handed), func(t taskmodel.Task) bool { return t.ID == id })
		free, ferr := e.withoutWork(ctx, []string{b.SessionID}, others, rows, reviews, at)
		if ferr != nil {
			return ferr
		}
		b.State = model.AuthorBusy
		if len(free) > 0 {
			b.State = model.AuthorFree
		}
	}
	return nil
}

// addAuthors tells of each back whose commit it is about.
func (e *Events) addAuthors(ctx context.Context, q *orchestrator.EventQuery, events []model.Event) error {
	var keys []string
	for i := range events {
		if cameBack(&events[i]) {
			keys = append(keys, events[i].TaskKey)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "key", Value: bson.D{{Key: opIn, Value: keys}}}, {Key: fieldProject, Value: q.ProjectID}, {Key: "deletedAt", Value: nil}}, append([]string{"key", "assignment", "claim"}, waitFields...)...)
	if err != nil {
		return err
	}
	ids, sent := make([]bson.ObjectID, len(tasks)), make([]*taskmodel.Task, len(tasks))
	for i := range tasks {
		ids[i], sent[i] = tasks[i].ID, &tasks[i]
	}
	waiting, err := e.backsThatWait(ctx, sent, q.Until)
	if err != nil {
		return err
	}
	backs, err := e.Backs(ctx, ids, forTasks(q), q.Until)
	if err != nil {
		return err
	}
	for i := range tasks {
		t, b := &tasks[i], backs[tasks[i].ID]
		for j := range events {
			ev := &events[j]
			if ev.TaskKey != t.Key || !cameBack(ev) {
				continue
			}
			ev.Claimed = t.Claim.ActiveAt(q.Until)
			ev.OnHold = waiting[t.ID] || t.Status == taskmodel.StatusHold && t.WorkStatus() == taskmodel.StatusInProgress
			if b != nil && ev.Kind == model.EventVerdict && ev.At.Equal(b.At) {
				ev.Author = b
			}
			if t.Assignment.ActiveAt(q.Until) {
				ev.AssignedTo = t.Assignment.SessionID
			}
		}
	}
	return nil
}

// cameBack: a verdict that is a back, the step back of the status, or a move to in progress
// by somebody else: each leaves a task in progress that may have no holder.
func cameBack(e *model.Event) bool {
	return e.Kind == model.EventBack || e.Kind == model.EventMoved || e.Kind == model.EventVerdict && e.Detail == taskmodel.ReviewBack
}
