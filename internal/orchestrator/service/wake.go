package service

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/pkg/logctx"
)

const (
	// settle is how old an event must be to be read: one that is being stored
	// now has its time already, and would be skipped for good.
	settle = 2 * time.Second
	// firstRetry is the wait after a run that ended before it was done. It
	// doubles with each one in a row, up to the heartbeat.
	firstRetry = time.Minute
)

// Next says when to look at the project again.
type Next struct {
	// Over: it is off or paused, only a step of the owner changes that.
	Over bool
	// At is the time to look again when nothing happens before.
	At time.Time
	// Unsent are the notices to give to the next look.
	Unsent []orchestrator.BudgetNotice
}

// Wake looks at the project and starts the run of its orchestrator when
// something happened, or when the heartbeat is due and finds something stuck. It may be called at any
// time and as often as one likes: what happened is read from stored data, from
// where the last run that finished its turn stopped reading. Only unsent, the
// notices an earlier look could not write, is not stored anywhere else.
func (s *Service) Wake(ctx context.Context, projectID bson.ObjectID, unsent []orchestrator.BudgetNotice) (Next, error) {
	if s.cfg.Own == nil {
		return Next{}, errNoStart
	}
	now := s.now() // before the reads: a step of the owner during them is seen next time
	st, err := s.State(ctx, projectID)
	if err != nil {
		return Next{}, err
	}
	if st.Session != nil {
		if err = s.noteTick(ctx, projectID, st.Session.RunID, st.Live); err != nil {
			return Next{}, err
		}
	}
	unsent, fresh, err := s.noticesOfLook(ctx, st, unsent)
	if err != nil {
		return Next{}, err
	}
	if fresh {
		return Next{At: now, Unsent: unsent}, nil // kept first: a failure below would lose them
	}
	texts := s.textsToRead(ctx, st, now)
	next, err := s.startIfDue(ctx, st, now)
	if err != nil {
		return Next{}, err
	}
	if !texts.IsZero() {
		next.sooner(texts)
	}
	if len(unsent) > 0 { // also during a pause: the reviews go on and can reach their limit
		next.sooner(now.Add(noticeRetry))
	}
	if first := dayStart(st.At).Add(settle); dayUnclosed(st) && st.At.Before(first) {
		next.sooner(first)
	}
	next.Unsent = unsent
	return next, nil
}

func (n *Next) sooner(at time.Time) {
	if n.Over || n.At.After(at) {
		n.Over, n.At = false, at
	}
}

// startIfDue starts the run when there is a reason, and says when to look again.
func (s *Service) startIfDue(ctx context.Context, st *orchestrator.State, now time.Time) (Next, error) {
	set := st.Settings
	pulse := time.Duration(set.Heartbeat) * time.Minute
	switch {
	case !set.On || set.Paused:
		return s.letGo(ctx, st, now)
	case st.Running != nil:
		return s.watchTurn(ctx, st.Session, now), nil // its end wakes the project
	case st.Status == orchestrator.StatusLimit:
		// Not only at midnight: the reviews may reach their own limit meanwhile.
		return Next{At: earlier(now.Add(pulse), dayStart(now).AddDate(0, 0, 1))}, nil
	}
	declines := s.endDeclined(ctx, set, now) // first: a back among them is handed out at once
	seen := &candidates{}
	critical, unread := s.criticalOpen(ctx, set, now, seen)
	look := bson.NewObjectID() // it keeps the sessions that this look gives something
	defer s.endLook(ctx, set, look)
	near := s.handApproved(ctx, set, now, look, critical, seen)    // closest to a release: before the backs
	again, unsettled := s.handBacks(ctx, set, now, look, critical) // before the events are read: the run is told who has it
	if unsettled != "" {
		return Next{At: again}, s.keepWhy(ctx, set, unsettled) // the events stay for the next look
	}
	if set.NotStarted == backsWait || set.NotStarted == reservedWait {
		if err := s.keepWhy(ctx, set, ""); err != nil {
			return Next{}, err
		}
		set.NotStarted = ""
	}
	work := sooner(sooner(s.handWork(ctx, set, now, look, critical, !unread.IsZero(), seen), unread), near) // after the backs; before a run, which is told who has it
	if critical {                                                                                           // this look may have given it away: then the other free sessions get lower work
		work = sooner(work, now.Add(handRetry))
	}
	next, err := s.startOnEvents(ctx, st, now)
	for _, at := range []time.Time{again, declines, work} {
		if err == nil && !at.IsZero() {
			next.sooner(at)
		}
	}
	return next, err
}

// startOnEvents starts the run when something happened or stands still.
func (s *Service) startOnEvents(ctx context.Context, st *orchestrator.State, now time.Time) (Next, error) {
	set := st.Settings
	projectID, pulse := set.ProjectID, time.Duration(set.Heartbeat)*time.Minute
	l, err := s.lately(ctx, set)
	if err != nil {
		return Next{}, err
	}
	if l.retryAt.After(now) {
		return Next{At: l.retryAt}, nil
	}
	through := now.Add(-settle)
	events, err := s.cfg.Events.Between(ctx, &orchestrator.EventQuery{
		ProjectID: projectID, ProjectKey: projectKey(set.Goal), Sessions: slices.Concat(set.Sessions, set.Reviewers), Reviewers: set.Reviewers, Owner: set.OwnerID, Since: l.since, Until: through, LettersSince: l.on,
	})
	if err != nil {
		return Next{}, err
	}
	if events, err = s.unread(ctx, projectID, events); err != nil {
		return Next{}, err
	}
	events, mail := takeMail(events)
	mail.owner = set.OwnerID
	w := &wakeUp{events: stillOpen(events, set), mail: mail, heartbeat: pulse, goal: set.Goal}
	if l.step { // of the owner, not named to a run yet
		w.step = set.WokenBy
	}
	last := l.started
	if set.CheckedAt.After(last) {
		last = set.CheckedAt
	}
	due := last.Add(pulse)
	if w.silent() && now.Before(due) {
		return s.lookAgain(ctx, projectID, now, due)
	}
	if w.silent() {
		quiet, qerr := s.heartbeat(ctx, set, w, through)
		if qerr != nil {
			return Next{}, qerr
		}
		if quiet {
			return s.lookAgain(ctx, projectID, now, now.Add(pulse))
		}
	}
	if at := gathered(w, events, now); at.After(now) {
		return Next{At: at}, nil
	}
	if !w.silent() { // the heartbeat looked already
		if err = s.lookAround(ctx, st, w, through); err != nil {
			return Next{}, err
		}
	}
	s.markTexts(ctx, set, w.events)
	s.markTexts(ctx, set, w.stuck)
	if err = s.startWoken(ctx, set, w, through); err != nil {
		return s.notStarted(ctx, set, err, now.Add(pulse))
	}
	return Next{At: now.Add(min(pulse, turnLook))}, nil // a turn is open now
}

// RunEnded notes that a run is over. It returns the project whose orchestrator
// answers for the run or whose budget pays for the review it was, false when there
// is none.
func (s *Service) RunEnded(ctx context.Context, runID bson.ObjectID) (bson.ObjectID, bool, error) {
	projectID, ours, err := s.cfg.Store.ProjectOf(ctx, runID)
	if err == nil && ours {
		if err = s.lastTick(ctx, projectID, runID); err != nil {
			return bson.ObjectID{}, false, err
		}
		projectID, ours, err = s.cfg.Store.EndRun(ctx, runID, s.now())
	}
	started := ours
	if err == nil && !ours {
		projectID, ours, err = s.cfg.Facts.ReviewPaidBy(ctx, runID)
	}
	if err == nil && ours {
		s.changed(ctx, projectID) // the card shows how long it took
	}
	if err == nil && started {
		if lerr := s.ReadLogs(ctx); lerr != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: a log is read again in a minute", zap.Error(lerr))
		}
	}
	return projectID, ours, err
}
