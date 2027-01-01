package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// orchestratorRank is above every task: nothing holds up the one who hands out work.
const orchestratorRank = 4

var priorityRanks = map[string]int{
	taskmodel.PriorityCritical: 3, taskmodel.PriorityHigh: 2, taskmodel.PriorityMedium: 1, taskmodel.PriorityLow: 0,
}

// rank sets the place in line from what is so now: a later change of the task's priority
// does not move a queued run. A task without a valid priority counts as medium.
func (s *RunStorage) rank(ctx context.Context, r *model.Run) error {
	if r.Orchestrator != nil {
		r.Rank = orchestratorRank
		return nil
	}
	var task struct {
		Priority string `bson:"priority"`
	}
	err := s.tasks.FindOne(ctx, bson.D{{Key: "_id", Value: r.TaskID}, {Key: "tenantID", Value: r.TenantID}},
		options.FindOne().SetProjection(bson.D{{Key: "priority", Value: 1}})).Decode(&task)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return fmt.Errorf("read the priority of the task: %w", err)
	}
	rank, ok := priorityRanks[task.Priority]
	if !ok {
		rank = priorityRanks[taskmodel.PriorityMedium]
	}
	r.Rank = rank
	return nil
}

// queueOrder is the order of the line. A run from before the ranks has none and comes last.
func queueOrder() bson.D {
	return bson.D{{Key: "rank", Value: -1}, {Key: "createdAt", Value: 1}, {Key: "_id", Value: 1}}
}

// OldestQueued returns the queued run of the tenant that is first in line among those that
// runnerID may take: the highest rank, then the oldest.
// It may take one that is not pinned, or pinned to it (a resume), and in one of the
// modes it can run (empty = any: older runners omit this). skip leaves runs out.
func (s *RunStorage) OldestQueued(ctx context.Context, tenantID, ownerID string, runnerID bson.ObjectID, modes, pipelines []string, danger, orchestrates bool, skip ...bson.ObjectID) (*model.Run, error) {
	var r model.Run
	filter := bson.D{
		{Key: "tenantID", Value: tenantID},
		{Key: fieldState, Value: model.RunQueued},
		{Key: "$or", Value: bson.A{bson.D{{Key: "pinnedRunnerID", Value: nil}}, bson.D{{Key: "pinnedRunnerID", Value: runnerID}}}},
	}
	if len(skip) > 0 {
		filter = append(filter, bson.E{Key: "_id", Value: bson.D{{Key: "$nin", Value: skip}}})
	}
	if len(modes) > 0 {
		filter = append(filter, bson.E{Key: "mode", Value: bson.D{{Key: "$in", Value: modes}}})
	}
	if !danger { // an older runner would start it with approvals
		filter = append(filter, bson.E{Key: "danger", Value: bson.D{{Key: "$ne", Value: true}}})
	}
	if !orchestrates { // an older runner would give it every tool
		filter = append(filter, bson.E{Key: fieldOrchestrator, Value: nil})
	}
	filter = append(filter, commitFilter(pipelines)...)
	filter = append(filter, mg.OwnerMatch(tenantID, ownerID), bson.E{Key: "$and", Value: bson.A{pipelineFilter(pipelines)}})
	err := s.coll.FindOne(ctx, filter,
		options.FindOne().SetSort(queueOrder())).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find queued run: %w", err)
	}
	return &r, nil
}
