// Package spend answers "what did this task cost": the price of its auto
// runs (as the agent CLI reported it per step) plus the price of its share of
// the Claude Code and Codex sessions that claimed or reviewed it (tokens priced by pkg/llmprice).
// It only reads what other domains stored; nothing here calls an outside
// service, so the task page row stays within the request budget.
package spend

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/spend/model"
)

// Reader is what the task page and MCP get_task use.
type Reader interface {
	// ForTask is the spend of one task, its sessions up to a minute behind
	// (the waiter sums them). The caller has already checked
	// access to the task (it loaded it through the task service).
	ForTask(ctx context.Context, taskID bson.ObjectID) (*model.Spend, error)
	// ReviewPrices is Spend.ReviewPrices alone: one small read. The caller has
	// already checked access to the task.
	ReviewPrices(ctx context.Context, taskID bson.ObjectID) (map[string]model.ReviewPrice, error)
}

// TotalReader is what the weekly table of the project page uses.
type TotalReader interface {
	// Totals is what each of the tasks cost, the same sums as ForTask, up to
	// a minute behind it. A task nothing ran on is missing. The caller has
	// already checked access to the tasks.
	Totals(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.Total, error)
}

// RunCosts reads what the price of the tasks' runs needs (runner storage).
type RunCosts interface {
	CostRuns(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]runnermodel.CostRuns, error)
}
