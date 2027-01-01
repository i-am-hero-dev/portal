package mcpserver

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	spendmodel "iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/llmprice"
	"iamhero.dev/pkg/logctx"
)

// SpendView is what a task cost, in get_task: the auto runs (price reported
// by the agent CLI per step) and the task's share of agent sessions
// (tokens priced per model). USD at the API list prices of Anthropic
// and OpenAI; on a subscription it is the API-equivalent price, not a bill.
type SpendView struct {
	TotalUSD float64 `json:"total_usd"`
	// Partial is true when some part has no price: the total is then a lower
	// bound (see runs.unknown_steps, sessions.unknown, sessions.unpriced_answers).
	Partial       bool                 `json:"partial"`
	PricesChecked string               `json:"prices_checked"`
	Runs          SpendRunsView        `json:"runs"`
	Sessions      eventmodel.TaskUsage `json:"sessions"`
	// ReviewsToday is the part of the runs that reviewed the task today (UTC).
	ReviewsToday spendmodel.ReviewSpend            `json:"reviews_today"`
	reviewPrices map[string]spendmodel.ReviewPrice // by the session of the reviewer
}

// priceReviews puts the price of each hosted review on its verdict.
func (v *SpendView) priceReviews(reviews []ReviewView) {
	if v == nil {
		return
	}
	for i := range reviews {
		p := v.reviewPrices[reviews[i].session]
		reviews[i].CostUSD, reviews[i].CostPartial = p.USD, p.Floor
	}
}

// SpendRunsView is the auto-run part of SpendView.
type SpendRunsView struct {
	USD   float64 `json:"usd"`
	Count int     `json:"count"`
	// UnknownSteps counts finished agent or review steps without a price.
	UnknownSteps int `json:"unknown_steps"`
	// Capped: the task has more runs than count; only the newest were
	// summed, so usd is a lower bound (partial is true).
	Capped bool `json:"capped,omitempty"`
	// Models is the runs' token use per model; TokensUnknown counts
	// finished agent or review steps that reported none.
	Models        []runnermodel.StepModel `json:"models,omitempty"`
	TokensUnknown int                     `json:"tokens_unknown,omitempty"`
}

// taskSpend is the spend of the task for get_task; nil when the hub has no
// spend reader or nothing ran on the task. A read error leaves it out (the
// task itself still answers) and is logged.
func (s *Server) taskSpend(ctx context.Context, taskID string) *SpendView {
	if s.cfg.Spend == nil {
		return nil
	}
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil
	}
	sp, err := s.cfg.Spend.ForTask(ctx, id)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("task spend", zap.String("task", taskID), zap.Error(err))
		return nil
	}
	if sp.Empty() {
		return nil
	}
	return &SpendView{
		TotalUSD: sp.TotalUSD(), Partial: sp.Partial(), PricesChecked: llmprice.CheckedOn,
		Runs: SpendRunsView{USD: sp.Runs.USD, Count: sp.RunCount, UnknownSteps: sp.Runs.Unknown, Capped: sp.RunsCapped,
			Models: sp.Runs.Models, TokensUnknown: sp.Runs.TokensUnknown},
		Sessions: sp.Sessions, ReviewsToday: sp.ReviewsToday, reviewPrices: sp.ReviewPrices,
	}
}
