package service

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
)

// lately is what the last own runs say about the next one.
type lately struct {
	on      time.Time // the orchestrator is on since then
	since   time.Time // events before it were named to a run that finished
	started time.Time // of the newest run, or when the owner last did something
	retryAt time.Time // no run starts before it
	step    bool      // the last step of the owner was not named to one yet
}

func (s *Service) lately(ctx context.Context, set *model.Settings) (*lately, error) {
	on := set.OnAt
	if on.IsZero() { // it was on before iamhero kept that
		on = set.UpdatedAt
	}
	l := &lately{on: on, since: on, started: on, step: !set.WokenAt.IsZero()}
	if set.WokenAt.After(l.started) {
		l.started = set.WokenAt
	}
	newest, handled, lost, err := s.lastHandled(ctx, set.ProjectID, on)
	if err != nil || newest == nil {
		return l, err
	}
	if newest.At.After(l.started) {
		l.started = newest.At
	}
	if handled != nil {
		l.since = handled.Through
		l.step = set.WokenAt.After(l.since.Add(settle)) // that run looked then
	}
	if lost > 0 && !set.WokenAt.After(newest.At) {
		wait := min(firstRetry<<min(lost-1, 10), time.Duration(set.Heartbeat)*time.Minute)
		l.retryAt = newest.At.Add(wait)
	}
	return l, nil
}

// lastHandled returns the newest own run since the orchestrator is on, the
// newest one that finished its turn, and how many after that did not. It looks
// back as far as it takes: after a month of silence the same events must not
// come again.
func (s *Service) lastHandled(ctx context.Context, projectID bson.ObjectID, on time.Time) (newest, last *model.Run, lost int, err error) {
	const batch = 50 // nearly always the first one has it
	before := s.now().Add(time.Hour)
	for {
		runs, err := s.cfg.Store.OwnRuns(ctx, projectID, on, before, batch)
		if err != nil || len(runs) == 0 {
			return newest, nil, lost, err
		}
		if newest == nil {
			newest = &runs[0]
		}
		ids := make([]bson.ObjectID, len(runs))
		for i := range runs {
			ids[i] = runs[i].RunID
		}
		handled, err := s.cfg.Events.Handled(ctx, ids)
		if err != nil {
			return nil, nil, 0, err
		}
		if i := slices.IndexFunc(runs, func(r model.Run) bool { return slices.Contains(handled, r.RunID) }); i >= 0 {
			return newest, &runs[i], lost + i, nil
		}
		lost += len(runs)
		before = runs[len(runs)-1].At
	}
}
