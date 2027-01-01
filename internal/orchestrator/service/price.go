package service

import (
	"context"
	"time"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// pricedRuns is how many of the runs before the first session that stays are
// compared with its ticks.
const pricedRuns = 100

// price compares the ticks of today with the runs from when each event started a
// session of its own. runs are the newest first.
func (s *Service) price(ctx context.Context, runs []model.Run, day time.Time, todayUSD float64) (orchestrator.Price, error) {
	p := orchestrator.Price{TodayUSD: todayUSD}
	var old []model.Run
	for i := range runs {
		r := &runs[i]
		switch {
		case r.Role != model.RoleOrchestrator:
		case r.Session.IsZero() && r.Rules == "":
			if len(old) < pricedRuns {
				old = append(old, *r)
			}
		case !r.At.Before(day):
			p.Ticks++
			if r.Done {
				p.Ended++
				p.EndedUSD += r.USD
			}
		}
	}
	if len(old) == 0 || p.Ticks == 0 && p.TodayUSD == 0 {
		return p, nil // nothing to compare
	}
	results, err := s.cfg.Facts.Results(ctx, model.Hosts(old))
	if err != nil {
		return p, err
	}
	for i := range old {
		if r, ok := results[old[i].RunID]; ok && !r.Live {
			p.Runs++
			p.RunUSD += r.USD
			p.Span = old[0].At.Sub(old[i].At)
		}
	}
	return p, nil
}
