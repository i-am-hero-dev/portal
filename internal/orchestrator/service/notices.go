package service

import (
	"context"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/logctx"
)

// How a notice reaches the owner, once each:
//
//  1. It is noticed: by a look or a start (dueNotices), and once more after the end
//     of each day (lastDay), for what was spent after the last look of that day.
//  2. It is written (tell). Its note has an id of its own, so nothing has to keep
//     two writers apart, and a try whose outcome is unknown is just repeated.
//  3. One that could not be written goes back to the workflow of the project with
//     its numbers, before anything else is done. Temporal keeps it, whatever the
//     budget, the day or the database do meanwhile. A stop takes the numbers of now
//     again when it is written (refresh).

// noticesOfLook tells the owner what is due at a look of the workflow. kept are the
// notices the workflow has from before. It returns those that are still to be
// written; fresh: some of them the workflow does not have yet.
func (s *Service) noticesOfLook(ctx context.Context, st *orchestrator.State, kept []orchestrator.BudgetNotice) (unsent []orchestrator.BudgetNotice, fresh bool, err error) {
	last, day, err := s.lastDay(ctx, st)
	if err != nil {
		return nil, false, err // like any other read: the look is repeated with kept
	}
	unsent = s.tell(ctx, st, slices.Concat(kept, last, dueNotices(st)))
	fresh = slices.ContainsFunc(unsent, func(n orchestrator.BudgetNotice) bool { return !has(kept, &n) }) //nolint:gocritic // a few
	if day != "" && !fresh {
		if err = s.cfg.Store.CloseDay(ctx, st.Settings.ProjectID, day); err != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: the budgets of a day are looked at again", zap.String("day", day), zap.Error(err))
		}
	}
	return unsent, fresh, nil
}

// dueNotices are the notices of the budgets as they are now. A jump over a limit has
// only the one of the stop.
func dueNotices(st *orchestrator.State) []orchestrator.BudgetNotice {
	if !st.Settings.On {
		return nil
	}
	var out []orchestrator.BudgetNotice
	for _, b := range []*orchestrator.Budget{st.Daily(), st.ReviewBudget()} {
		if b == nil || b.LimitUSD <= 0 {
			continue
		}
		if kind := b.Notice(); kind != "" {
			out = append(out, *budgetNotice(st, b, kind))
		}
	}
	return out
}

// dayUnclosed reports whether the day before was not looked at since its end, and
// the limits were there on it.
func dayUnclosed(st *orchestrator.State) bool {
	today := dayStart(st.At)
	return st.Settings.On && st.Settings.OnAt.Before(today) && st.Settings.ClosedDay < model.NoticeDay(today.Add(-1))
}

// lastDay returns what was due at the end of the day before and which day that is,
// "" when there is nothing to look at.
func (s *Service) lastDay(ctx context.Context, st *orchestrator.State) (due []orchestrator.BudgetNotice, day string, err error) {
	today := dayStart(st.At)
	if s.cfg.Notify == nil || !dayUnclosed(st) || st.At.Before(today.Add(settle)) {
		return nil, "", nil
	}
	end := today.Add(-time.Millisecond)
	past, err := s.stateAt(ctx, st.Settings.ProjectID, end)
	if err != nil {
		return nil, "", err
	}
	return slices.DeleteFunc(dueNotices(past), func(n orchestrator.BudgetNotice) bool { //nolint:gocritic // a few
		// The limit of that day was another one, or nobody knows: iamhero did not keep it
		// before it closed days.
		return !n.Since.Before(today) || n.Since.IsZero() && st.Settings.ClosedDay == ""
	}), model.NoticeDay(end), nil
}

// tell writes the notices and returns those that are still to be written. A failure
// costs nothing else.
func (s *Service) tell(ctx context.Context, st *orchestrator.State, due []orchestrator.BudgetNotice) (unsent []orchestrator.BudgetNotice) {
	if s.cfg.Notify == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, noticesTime)
	defer cancel()
	for i := range due {
		n := &due[i]
		if has(due[:i], n) { // the first one has the numbers of the moment a warning was noticed
			continue
		}
		refresh(st, n)
		n.Late = late(st, n)
		if err := s.write(ctx, st.Settings, n); err != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: budget notice not written",
				zap.String("project_id", st.Settings.ProjectID.Hex()), zap.String("notice", string(n.Kind)), zap.Error(err))
			unsent = append(unsent, *n)
		}
	}
	return unsent
}

// write writes one notice, unless the owner was told or its limit is not there any
// more. nil: nothing is left to do for it.
func (s *Service) write(ctx context.Context, seen *model.Settings, n *orchestrator.BudgetNotice) error {
	if seen.Told(n.Kind) == n.Day && seen.Since(n.Kind).Equal(n.Since) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, noticeTime)
	defer cancel()
	set, err := s.cfg.Store.Get(ctx, seen.ProjectID) // the owner may have changed the limit since
	if err != nil {
		return err
	}
	if !set.On || !set.Since(n.Kind).Equal(n.Since) || set.Told(n.Kind) == n.Day {
		return nil
	}
	if err = s.cfg.Notify.Budget(ctx, set, n); err != nil {
		return err
	}
	log := logctx.L(ctx, s.cfg.Logger).With(zap.String("project_id", set.ProjectID.Hex()), zap.String("notice", string(n.Kind)))
	log.Info("orchestrator: the owner is told of the day budget", zap.String("day", n.Day), zap.Float64("spent", n.Spent.USD), zap.Float64("limit", n.LimitUSD))
	if err = s.cfg.Store.MarkTold(ctx, set.ProjectID, n.Kind, n.Day, n.Since); err != nil {
		log.Warn("orchestrator: the next look finds the budget note in the inbox", zap.Error(err))
	}
	return nil
}

func has(all []orchestrator.BudgetNotice, n *orchestrator.BudgetNotice) bool {
	return slices.ContainsFunc(all, func(o orchestrator.BudgetNotice) bool { return o.Same(n) }) //nolint:gocritic // a few
}

// refresh gives a stop that is written on its day the numbers of now: it says what goes
// on and what does not, and the other budget may be used up since it was noticed. A
// warning keeps the numbers and the forecast it had.
func refresh(st *orchestrator.State, n *orchestrator.BudgetNotice) {
	if !n.Used() {
		return
	}
	now := dueNotices(st)
	for i := range now {
		if now[i].Same(n) {
			*n = now[i]
		}
	}
}

func late(st *orchestrator.State, n *orchestrator.BudgetNotice) orchestrator.Late {
	b := st.Daily()
	if n.Reviews {
		b = st.ReviewBudget()
	}
	switch {
	case n.Day != model.NoticeDay(st.At):
		return orchestrator.LateDay
	case !n.Used() && b != nil && b.Used():
		return orchestrator.LateStopped
	case !n.Used() && st.At.Sub(n.At) > noticeFresh:
		return orchestrator.LateHours
	}
	return ""
}

func budgetNotice(st *orchestrator.State, b *orchestrator.Budget, kind model.Notice) *orchestrator.BudgetNotice {
	now := st.At
	n := &orchestrator.BudgetNotice{
		Budget: *b, Kind: kind, At: now, Day: model.NoticeDay(now), Since: st.Settings.Since(kind), WorkUSD: st.Work.USD, ReviewsUSD: st.Reviews.USD,
	}
	other := st.Daily()
	if !b.Reviews {
		other = st.ReviewBudget()
	}
	n.OtherUsed = other != nil && other.Used()
	n.PerHour = b.Spent.Recent / max(now.Sub(rateFrom(now)), minRateSpan).Hours()
	left := b.LimitUSD - b.Spent.USD
	if hours := dayStart(now).AddDate(0, 0, 1).Sub(now).Hours(); left > 0 && n.PerHour*hours > left {
		n.RunsOut = now.Add(time.Duration(left / n.PerHour * float64(time.Hour)))
	}
	return n
}
