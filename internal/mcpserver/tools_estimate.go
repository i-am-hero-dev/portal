package mcpserver

import (
	"context"
	"slices"
	"time"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// estimateKeys is how many of the tasks behind an estimate get_task names.
const estimateKeys = 20

// EstimateView is what the done tasks of one tier of the project cost, in
// get_task of an open task. USD like spend.total_usd. It is a comparison, not a
// budget.
type EstimateView struct {
	Tier string `json:"tier"`
	// Enough is false below 5 tasks with a known spend: then there are no numbers.
	Enough    bool     `json:"enough"`
	MedianUSD *float64 `json:"median_usd,omitempty"`
	P25USD    *float64 `json:"p25_usd,omitempty"`
	P75USD    *float64 `json:"p75_usd,omitempty"`
	// DoneTasks counts the tasks with a known spend, LeftOut those without.
	DoneTasks int `json:"done_tasks"`
	LeftOut   int `json:"left_out"`
	// TaskKeys names the last finished of the done tasks, at most 20.
	TaskKeys  []string `json:"task_keys,omitempty"`
	CountedAt string   `json:"counted_at,omitempty"`
}

// taskEstimate is empty for a closed task and for one without a tier. A read
// error leaves it out and is logged. keys: name the tasks behind it.
func (s *Server) taskEstimate(ctx context.Context, t *taskmodel.Task, tier *TaskTierView, keys bool) []EstimateView {
	if s.cfg.Estimates == nil || tier == nil || taskmodel.IsClosed(t.Status) {
		return nil
	}
	names := slices.DeleteFunc(slices.Clone(tier.Effective), func(n string) bool { return slices.Contains(tier.NotInSet, n) })
	list, err := s.cfg.Estimates.Estimates(ctx, t.ProjectID, names, estimateKeys)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("task cost estimate", zap.String("task", t.Key), zap.Error(err))
		return nil
	}
	out := make([]EstimateView, len(list))
	for i := range list {
		e := &list[i]
		out[i] = EstimateView{Tier: e.Tier, Enough: e.Enough(), DoneTasks: e.Known, LeftOut: e.LeftOut}
		if e.Enough() {
			out[i].MedianUSD, out[i].P25USD, out[i].P75USD = &e.MedianUSD, &e.P25USD, &e.P75USD
		}
		if !e.CountedAt.IsZero() {
			out[i].CountedAt = e.CountedAt.UTC().Format(time.RFC3339)
		}
		for j := range e.Tasks {
			if keys {
				out[i].TaskKeys = append(out[i].TaskKeys, e.Tasks[j].Key)
			}
		}
	}
	return out
}
