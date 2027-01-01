package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// maxCostRuns bounds the runs read for a task's spend; a task with more runs
// than this is far outside normal use, and the read must stay small.
const maxCostRuns = 500

// maxCostRunsMany bounds one read of the runs of several tasks (a week of a
// project), whatever maxCostRuns allows each of them.
const maxCostRunsMany = 5000

// fieldCreatedAt is the run's creation time; the newest runs come first.
const fieldCreatedAt = "createdAt"

// CostRuns returns, per task, the newest runs (tenant-scoped) with only the
// fields Run.Cost needs: one query on the (tenantID, taskID, createdAt)
// index however many tasks, no logs, prompts or secrets loaded. A task
// without runs is missing from the result. Capped is set on a task with more
// than maxCostRuns runs: the older ones are left out, so their sum is a lower
// bound and must be shown as one. When all the tasks together have more than
// maxCostRunsMany, nobody knows whose runs were left out, and every task of
// the result is capped. The runs of an orchestrator are not work on their goal and are
// left out.
func (s *RunStorage) CostRuns(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.CostRuns, error) {
	out := make(map[bson.ObjectID]model.CostRuns, len(taskIDs))
	if len(taskIDs) == 0 {
		return out, nil
	}
	limit := min(len(taskIDs)*(maxCostRuns+1), maxCostRunsMany+1)
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}}, {Key: fieldOrchestrator, Value: nil}})
	proj := bson.D{{Key: "taskID", Value: 1}, {Key: "steps.name", Value: 1}, {Key: "steps.status", Value: 1}, {Key: "steps.costUSD", Value: 1}, {Key: "steps.models", Value: 1},
		{Key: fieldState, Value: 1}, {Key: "sessionHigh", Value: 1}, {Key: "hosted.costUSD", Value: 1}, {Key: "hosted.costWhole", Value: 1},
		{Key: "hosted.models", Value: 1}, {Key: "hosted.usage", Value: 1}, {Key: "mode", Value: 1}, {Key: fieldPipeline, Value: 1}, {Key: "runnerID", Value: 1}, {Key: "updatedAt", Value: 1}, {Key: "reviewTasks", Value: 1}, {Key: "reviewCommit.reviewID", Value: 1}, {Key: "review.kind", Value: 1}, {Key: "qa.sha", Value: 1}, {Key: fieldCreatedAt, Value: 1}}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(proj).
		SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find run costs: %w", err)
	}
	var runs []*model.Run
	if err = cur.All(ctx, &runs); err != nil {
		return nil, fmt.Errorf("decode run costs: %w", err)
	}
	cut := len(runs) > maxCostRunsMany
	for _, r := range runs {
		t := out[r.TaskID]
		if len(t.Runs) == maxCostRuns {
			t.Capped = true
		} else {
			t.Runs = append(t.Runs, r)
		}
		out[r.TaskID] = t
	}
	if cut {
		for _, id := range taskIDs {
			t := out[id]
			t.Capped = true
			out[id] = t
		}
	}
	return out, nil
}
