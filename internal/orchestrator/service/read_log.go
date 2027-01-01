package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/tenant"
)

const (
	// openLogs is how many logs one look reads, the newest first.
	openLogs = 100
	// logWait is how long after the end of a run what is missing in its session
	// may still come. After that the log is closed and says it is not complete.
	logWait = 5 * time.Minute
)

// ReadLogs brings the logs of the runs that are not read to their end up to
// date, of all tenants, from the stored events of their sessions. A log that
// fails stays open, so the next look reads it again: nothing is lost with a
// write. It may be called at any time and as often as one likes.
func (s *Service) ReadLogs(ctx context.Context) error {
	if s.cfg.Calls == nil {
		return nil
	}
	open, err := s.cfg.Store.OpenLogs(ctx, openLogs)
	if err != nil {
		return err
	}
	var errs []error
	for i := range open {
		if err := s.readLog(tenant.Set(ctx, open[i].TenantID), &open[i].Run); err != nil {
			errs = append(errs, fmt.Errorf("log of run %s: %w", open[i].RunID.Hex(), err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) readLog(ctx context.Context, r *model.Run) error {
	events, whole, err := s.cfg.Calls.SessionCalls(ctx, r.Host(), r.From, r.To)
	if err != nil {
		return err
	}
	steps, lost := stepsOf(events)
	known := whole && !lost
	l := *r.Log
	l.Tools, l.Refused = countTools(events), nil
	l.StepCount, l.Steps = len(steps), steps[:min(len(steps), model.MaxSteps)]
	for i := range steps[len(l.Steps):] {
		if st := &steps[len(l.Steps)+i]; st.Error != "" && len(l.Refused) < model.MaxSteps {
			l.Refused = append(l.Refused, *st)
		}
	}
	l.Open = r.EndedAt.IsZero() || !known && s.now().Before(r.EndedAt.Add(logWait))
	l.Partial = !l.Open && !known
	if l.Missed, l.MissedComments = nil, nil; l.Known() {
		l.Missed = l.MissedBy(steps, explained(events, steps))
		l.MissedComments = missedComments(l.Woke, events)
	}
	news := !l.Open || l.StepCount != r.Log.StepCount
	if !news && slices.Equal(l.Tools, r.Log.Tools) {
		return nil
	}
	if err := s.cfg.Store.SetSteps(ctx, r.RunID, &l); err != nil {
		return err
	}
	if news { // the open pages do not show the counts
		s.changed(ctx, r.ProjectID)
	}
	return nil
}
