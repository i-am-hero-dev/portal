package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// gather is how long a run waits after the first event for more: a verdict, the
// hand-over after it and the closing are one run, not three.
const gather = time.Minute

// gathered returns when the run for w may start. It counts from the first of all
// events: one that a later one replaced still began the wait, or a task that
// changes every few seconds would put the run off for ever. What the closing of a
// task made needless does not count: it stays unread until some run, and every
// event after it would find the minute over. The owner does not wait for more,
// neither for a step of theirs nor for what they wrote on a task, unless it needs
// nobody. A reviewer that is free does not either: its verdict came before the end
// of its turn. Nor does a session that asks for work.
func gathered(w *wakeUp, all []model.Event, now time.Time) time.Time {
	if w.step != "" || w.silent() {
		return now
	}
	for i := range w.events {
		e := &w.events[i]
		switch e.Kind {
		case model.EventAnswer, model.EventCommand, model.EventReviewer, model.EventAsks, model.EventMessage:
			if e.Silent(w.goal) {
				continue
			}
			return now
		}
	}
	first := now
	for i := range all {
		if e := &all[i]; e.At.Before(first) && !e.Silent(w.goal) && !beforeClosing(e) {
			first = e.At
		}
	}
	return first.Add(gather)
}

// lookAgain returns the time of the next look when no run starts now: due, or
// sooner when an assignment, a review or a defer date runs out before.
func (s *Service) lookAgain(ctx context.Context, projectID bson.ObjectID, now, due time.Time) (Next, error) {
	at, err := s.cfg.Events.NextDue(ctx, projectID, now.Add(-settle))
	if err != nil {
		return Next{}, err
	}
	if at = at.Add(settle + time.Second); at.After(now) && at.Before(due) {
		due = at
	}
	return Next{At: due}, nil
}

// beforeClosing: the task was closed after it, so nobody has to act on it.
func beforeClosing(e *model.Event) bool {
	return e.Kind != model.EventClosed && taskmodel.IsClosed(e.Status) && !e.At.After(e.ClosedAt)
}

// stillOpen drops what needs nobody any more: what happened to a task before it was closed, but
// for the closing itself, and the older of two that say the same. After a pause
// the closed ones go too.
func stillOpen(events []model.Event, set *model.Settings) []model.Event {
	type same struct {
		kind         model.EventKind
		task, detail string
		session      string
	}
	newest := map[same]int{}
	of := func(e *model.Event) same {
		k := same{kind: e.Kind, task: e.TaskKey, session: e.SessionID}
		if e.Kind == model.EventAnswer || e.Kind == model.EventMessage || e.Kind == model.EventUnanswered {
			k.detail = e.Detail // each question, message and comment is its own
		}
		if e.Kind == model.EventFailed {
			k.detail = e.Detail // so is each check, whichever commit failed last
		}
		if e.Pull != "" {
			k.detail = e.Pull // and each pull request
		}
		return k
	}
	for i := range events {
		newest[of(&events[i])] = i
	}
	var out []model.Event
	for i := range events {
		e := &events[i]
		closed := taskmodel.IsClosed(e.Status)
		beforeResume := set.WokenBy == model.EventResumed && e.At.Before(set.WokenAt)
		switch {
		case newest[of(e)] != i:
		case e.Kind == model.EventClosed && (!closed || beforeResume):
		case beforeClosing(e):
		default:
			out = append(out, *e)
		}
	}
	return out
}
