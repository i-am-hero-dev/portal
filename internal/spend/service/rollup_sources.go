package service

import (
	"context"
	"time"

	"iamhero.dev/internal/spend/model"
)

func (r *Rollup) changedSessions(ctx context.Context, from, until time.Time) ([]source, error) {
	list, err := r.sessions.UsageChanged(ctx, from, until)
	if err != nil {
		return nil, err
	}
	out := make([]source, len(list))
	for i, s := range list {
		out[i] = source{tenant: s.TenantID, name: model.SessionSource + s.SessionID, at: s.At, rows: func(ctx context.Context) ([]model.HourSpend, error) {
			hours, err := r.sessions.HoursOfSession(ctx, s.SessionID)
			rows := make([]model.HourSpend, len(hours))
			for i, h := range hours {
				rows[i] = model.HourSpend{TaskID: h.TaskID, Hour: h.Hour, USD: h.USD, UnpricedTokens: h.UnpricedTokens, Models: h.Models}
			}
			return rows, err
		}}
	}
	return out, nil
}

func (r *Rollup) changedRuns(ctx context.Context, from, until time.Time) ([]source, error) {
	list, err := r.runs.CostChanged(ctx, from, until)
	if err != nil {
		return nil, err
	}
	out := make([]source, len(list))
	for i, run := range list {
		out[i] = source{tenant: run.TenantID, name: "run:" + run.ID.Hex(), at: run.CostChangedAt(), rows: func(context.Context) ([]model.HourSpend, error) {
			hours := run.CostHours()
			rows := make([]model.HourSpend, len(hours))
			for i, h := range hours {
				rows[i] = model.HourSpend{TaskID: run.TaskID, Hour: h.Hour, USD: h.USD, UnpricedTokens: h.UnpricedTokens}
			}
			return rows, nil
		}}
	}
	return out, nil
}
