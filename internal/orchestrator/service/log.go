package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// LogPage is how many runs one page of the log has.
const LogPage = 10

// Log returns a page of the orchestrator's own runs, the newest first, that
// come after the cursor (zero: the newest ones). older: there are more.
func (s *Service) Log(ctx context.Context, projectID bson.ObjectID, before orchestrator.RunCursor) (page []orchestrator.LoggedRun, older bool, err error) {
	return s.RunsSince(ctx, projectID, time.Time{}, before, LogPage)
}

// RunsSince is Log for the runs that started from since on, up to limit of them.
func (s *Service) RunsSince(ctx context.Context, projectID bson.ObjectID, since time.Time, before orchestrator.RunCursor, limit int) (page []orchestrator.LoggedRun, older bool, err error) {
	runs, err := s.cfg.Store.LoggedRuns(ctx, projectID, since, before, limit+1)
	if err != nil || len(runs) == 0 {
		return nil, false, err
	}
	if older = len(runs) > limit; older {
		runs = runs[:limit]
	}
	page, err = s.withResults(ctx, runs)
	return page, older, err
}

func (s *Service) withResults(ctx context.Context, runs []model.Run) ([]orchestrator.LoggedRun, error) {
	results, err := s.cfg.Facts.Results(ctx, model.Hosts(runs))
	if err != nil {
		return nil, err
	}
	page := make([]orchestrator.LoggedRun, len(runs))
	for i := range runs {
		res, ok := results[runs[i].Host()]
		page[i] = orchestrator.LoggedRun{Run: runs[i], Result: res.OfTick(&runs[i]), Gone: !ok && !runs[i].Done}
	}
	return page, nil
}

// RunCalls returns one own run of the project and the calls it made after the
// first skip ones, up to limit, the oldest first, from the stored session. all is
// how many it made. whole: no call or answer is missing. Only for the person in
// ctx whose computer hosted it, as the session itself.
func (s *Service) RunCalls(ctx context.Context, projectID, runID bson.ObjectID, skip, limit int) (run *orchestrator.LoggedRun, calls []model.ToolUse, all int, whole bool, err error) {
	if s.cfg.Calls == nil {
		return nil, nil, 0, false, errors.New("orchestrator: no session store")
	}
	r, err := s.cfg.Store.OwnRun(ctx, projectID, runID)
	if err != nil {
		return nil, nil, 0, false, err
	}
	one, err := s.withResults(ctx, []model.Run{*r})
	if err != nil {
		return nil, nil, 0, false, err
	}
	if !one[0].Mine {
		return nil, nil, 0, false, orchestrator.ErrNotYours
	}
	events, whole, err := s.cfg.Calls.SessionCalls(ctx, r.Host(), r.From, r.To)
	if err != nil {
		return nil, nil, 0, false, err
	}
	calls, all, lost := usesOf(events, skip, limit)
	return &one[0], calls, all, whole && !lost, nil
}

// Woke returns the log of one run with what woke it, nil when none is kept.
// The caller checks who may see the run.
func (s *Service) Woke(ctx context.Context, runID bson.ObjectID) (*model.Log, error) {
	return s.cfg.Store.RunLog(ctx, runID)
}
