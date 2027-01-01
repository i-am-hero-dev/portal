package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

const (
	// remind is after how long a run is told again of what still stands still. A
	// run may have had a reason to leave it, so not at every heartbeat.
	remind = 6 * time.Hour
	// maxStuck is how many stuck things one run is told of. The next heartbeat
	// names the others. It has to stay under model.MaxReasons: what is not in the
	// log of the run counts as not told.
	maxStuck = 20
	// overlooked is how long a hand-over waits for its reviewer before a run that something
	// else starts is told of it. Until then its own event does, or iamhero starts the review.
	overlooked = 15 * time.Minute
)

// heartbeat looks, without a model, for what stands still. It puts into w what
// no run was told of lately. quiet: there is nothing like that, so no run
// starts, and the card says that it looked.
func (s *Service) heartbeat(ctx context.Context, set *model.Settings, w *wakeUp, at time.Time) (quiet bool, err error) {
	ok, err := s.goalStands(ctx, set)
	if err != nil || !ok {
		return false, err
	}
	found, err := s.stuck(ctx, set, at)
	if err != nil {
		return false, err
	}
	told, err := s.cfg.Events.Told(ctx, set.ProjectID, at.Add(-remind))
	if err != nil {
		return false, err
	}
	for i := range found {
		if e := &found[i]; !keptBack(e, at) && !knows(told, e) {
			w.stuck = append(w.stuck, found[i])
		}
	}
	if len(w.stuck) > 0 {
		w.stuck = w.stuck[:min(len(w.stuck), maxStuck)]
		return false, nil
	}
	if err = s.cfg.Store.SetChecked(ctx, set.ProjectID, s.now(), len(found)); err != nil {
		return false, err
	}
	if err = s.keepWhy(ctx, set, ""); err != nil { // nothing waits for the computer any more
		return false, err
	}
	s.changed(ctx, set.ProjectID)
	return true, nil
}

// keptBack: a run that reads up to at cannot count as told of e, whose time is not before it as
// both are stored, in milliseconds. A commit has its own clock, which may be ahead: not that.
func keptBack(e *model.Event, at time.Time) bool {
	return e.Kind != model.EventHoldsMain && !e.At.Before(at.Truncate(time.Millisecond))
}

// goalStands: false when the goal is cancelled or gone. The start is refused
// then, at no cost, and the card says why.
func (s *Service) goalStands(ctx context.Context, set *model.Settings) (bool, error) {
	goal, err := s.cfg.Tasks.GetByKey(ctx, set.Goal)
	var gone *errx.Error
	if errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the goal: %w", err)
	}
	return goal.Status != taskmodel.StatusCancelled && goal.ProjectID == set.ProjectID, nil
}

func (s *Service) stuck(ctx context.Context, set *model.Settings, at time.Time) ([]model.Event, error) {
	q := &orchestrator.StuckQuery{ProjectID: set.ProjectID, ProjectKey: projectKey(set.Goal), Goal: set.Goal, At: at}
	if err := s.holdsMain(ctx, set.ProjectID, q); err != nil {
		return nil, err
	}
	return s.cfg.Events.Stuck(ctx, q)
}

// lookAround puts into w what a run that events start has to know beside them. closable are
// the tasks that have their ok, wait for nothing and are not closed. Every run is told of
// them, not only the one of the heartbeat: on a busy day events start one run after the
// other, and no heartbeat comes. unreviewed and free say which events need a step.
func (s *Service) lookAround(ctx context.Context, st *orchestrator.State, w *wakeUp, at time.Time) error {
	set := st.Settings
	found, err := s.cfg.Events.Stuck(ctx, &orchestrator.StuckQuery{ProjectID: set.ProjectID, ProjectKey: projectKey(set.Goal), Goal: set.Goal, At: at})
	if err != nil {
		return err
	}
	w.unreviewed = map[string]bool{}
	if err = s.addOverlooked(ctx, set.ProjectID, w, found, at); err != nil {
		return err
	}
	for i := range found {
		switch e := &found[i]; {
		case e.Kind == model.EventUnclosed && e.Detail == "" && len(w.closable) < maxStuck:
			w.closable = append(w.closable, e.TaskKey)
		case e.Kind == model.EventUnreviewed && (e.NoCommit || e.ReportOnly || !st.ReviewsAll):
			w.unreviewed[e.TaskKey] = true
		}
	}
	if slices.ContainsFunc(w.events, func(e model.Event) bool { return e.Kind == model.EventReady }) {
		w.free, w.full = s.freeNow(ctx, set, at)
	}
	return nil
}

// addOverlooked names the tasks that have waited for a reviewer for a while and that no run
// was told of lately as such: one that was only told of the hand-over may have passed over it.
// While events start one run after the other no heartbeat finds them.
func (s *Service) addOverlooked(ctx context.Context, projectID bson.ObjectID, w *wakeUp, found []model.Event, at time.Time) error {
	named := map[string]bool{}
	for i := range w.events {
		named[w.events[i].TaskKey] = true
	}
	var waits []model.Event
	for i := range found {
		if e := &found[i]; (e.Kind == model.EventUnreviewed || e.Kind == model.EventAgreedAsked) && !named[e.TaskKey] && e.At.Before(at.Add(-overlooked)) {
			waits = append(waits, *e)
		}
	}
	if len(waits) == 0 {
		return nil
	}
	told, err := s.cfg.Events.Told(ctx, projectID, at.Add(-remind))
	if err != nil {
		return err
	}
	waits = slices.DeleteFunc(waits, func(e model.Event) bool { return knows(told, &e) }) //nolint:gocritic // a few
	w.events = slices.Concat(waits[:min(len(waits), maxStuck)], w.events)                 // of a long list the first ones are cut
	return nil
}

// freeNow are the sessions that can take a task, without those that wait for a usage limit.
// full: there are such sessions, and none is free. When nobody can tell who they are,
// there are none: the run starts all the same.
func (s *Service) freeNow(ctx context.Context, set *model.Settings, at time.Time) (free []string, full bool) {
	unread := func(err error) {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: free sessions not read", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
	}
	sessions := set.Sessions
	if s.cfg.HandOuts != nil {
		able, err := s.cfg.HandOuts.Able(actor.WithOwner(ctx, set.OwnerID), set.ProjectID, sessions)
		if err != nil {
			unread(err)
			return nil, false
		}
		sessions = able
	}
	if len(sessions) == 0 {
		return nil, false
	}
	free, err := s.cfg.Events.Free(ctx, sessions, at)
	if err != nil {
		unread(err)
		return nil, false
	}
	return free, len(free) == 0
}

// holdsMain adds the first commit that a review or a hold keeps back.
func (s *Service) holdsMain(ctx context.Context, projectID bson.ObjectID, q *orchestrator.StuckQuery) error {
	if s.cfg.Releases == nil {
		return nil
	}
	st, err := s.cfg.Releases.Candidate(ctx, projectID)
	if err != nil {
		return fmt.Errorf("read what holds main: %w", err)
	}
	b := st.Answer.Blocked
	if b == nil || b.Commit == nil {
		return nil
	}
	q.HoldsTasks = b.Tasks
	q.Holds = &model.Event{Kind: model.EventHoldsMain, At: b.Commit.At, SHA: b.Commit.SHA, Detail: string(b.Reason)}
	if len(b.Tasks) > 0 {
		q.Holds.TaskKey = b.Tasks[0]
	}
	return nil
}

// knows: one of the runs was told of it since it stands still. A log from before the
// session of an EventStuck was kept names only the task, and counts. A run that did
// nothing about the task and gave no reason does not count, but a second one does: else a
// model that never answers would start a run at every heartbeat.
func knows(told []model.Run, e *model.Event) bool {
	is := func(w model.Reason) bool {
		return w == reason(e) || e.Kind == model.EventStuck && w == (model.Reason{Kind: e.Kind, TaskKey: e.TaskKey})
	}
	since := e.At
	if e.Kind == model.EventUnreviewed {
		since = otherStepTold(told, e)
	}
	passedOver := 0
	for i := range told {
		r := &told[i]
		if r.Log == nil || !r.Through.After(since) || !slices.ContainsFunc(r.Log.Woke, is) {
			continue
		}
		missed := slices.Contains(r.Log.Missed, e.TaskKey) ||
			e.Kind == model.EventUnanswered && slices.Contains(r.Log.MissedComments, e.Detail)
		if e.TaskKey == "" || !missed {
			return true
		}
		passedOver++
	}
	return passedOver > 1
}

// otherStepTold is when a run last heard of e with another next step, e.At without one since.
// What was told before that says nothing about the step that e needs now.
func otherStepTold(told []model.Run, e *model.Event) time.Time {
	now, since := reason(e), e.At
	for i := range told {
		other := func(w model.Reason) bool { return w.Kind == now.Kind && w.TaskKey == now.TaskKey && w.Who != now.Who }
		if r := &told[i]; r.Log != nil && r.Through.After(since) && slices.ContainsFunc(r.Log.Woke, other) {
			since = r.Through
		}
	}
	return since
}
