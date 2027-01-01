package runnercli

import (
	"encoding/json"
	"sort"

	"github.com/i-am-hero-dev/agents/providers/claude/claudecli"
	"github.com/i-am-hero-dev/agents/providers/claude/runner"

	"iamhero.dev/internal/runner/model"
)

// resultModels reads the per-model token use from the agent CLI's result
// event (modelUsage). The SDK does not model that field on stream events,
// so it is read from the raw line. Nil when the event is not a result or
// carries no usage (an older CLI).
func resultModels(ev *claudecli.StreamEvent) []model.StepModel {
	if ev == nil || ev.Type != "result" || len(ev.Raw) == 0 {
		return nil
	}
	var r struct {
		ModelUsage map[string]*claudecli.ModelUsage `json:"modelUsage"`
	}
	if err := json.Unmarshal(ev.Raw, &r); err != nil || len(r.ModelUsage) == 0 {
		return nil
	}
	out := make([]model.StepModel, 0, len(r.ModelUsage))
	for name, u := range r.ModelUsage {
		if u == nil {
			continue
		}
		out = append(out, model.StepModel{
			Model: name, In: int64(u.InputTokens), Out: int64(u.OutputTokens),
			CacheRead: int64(u.CacheReadInputTokens), CacheWrite: int64(u.CacheCreationInputTokens),
			USD: u.CostUSD,
		})
	}
	// Map order is random; a stable order keeps reports comparable.
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out
}

// reportSpend hands the session's price and per-model tokens to onCost,
// when there is a callback and the CLI reported either.
func reportSpend(onCost func(float64, []model.StepModel), res *runner.Result, models []model.StepModel) {
	if onCost == nil {
		return
	}
	var usd float64
	if res != nil {
		usd = res.TotalCostUSD
	}
	if usd > 0 || len(models) > 0 {
		onCost(usd, models)
	}
}

// keepModels is the latest per-model usage seen in the stream: the result
// event's, or what was kept before.
func keepModels(kept []model.StepModel, ev *claudecli.StreamEvent) []model.StepModel {
	if m := resultModels(ev); m != nil {
		return m
	}
	return kept
}
