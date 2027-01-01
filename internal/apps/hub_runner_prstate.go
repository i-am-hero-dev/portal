package apps

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/proto"
)

// PRStates reads what GitHub told the hub of the tasks' PRs in one read, for
// the runner's sweep and for the commit a run starts from.
func (p taskPRs) PRStates(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]runnerhandlers.TaskPRState, error) {
	records, err := p.svc.ByTasks(ctx, ids)
	if err != nil {
		return nil, err
	}
	states := make(map[bson.ObjectID]runnerhandlers.TaskPRState, len(records))
	for id, record := range records {
		states[id] = taskPRState(record)
	}
	return states, nil
}

// taskPRState: a merged PR recorded without its last commit (before the hub
// kept it) is no proof of anything and is left out of Merged.
func taskPRState(rec *deliverymodel.Delivery) runnerhandlers.TaskPRState {
	st := runnerhandlers.TaskPRState{Closed: len(rec.PRs) > 0}
	for i := range rec.PRs {
		pr := &rec.PRs[i]
		st.Closed = st.Closed && pr.State == deliverymodel.PRClosed
		if pr.State == deliverymodel.PRMerged && pr.HeadSHA != "" && pr.MergeSHA != "" {
			st.Merged = append(st.Merged, proto.MergedBranch{Repo: pr.Repo, Branch: pr.Branch, Head: pr.HeadSHA, Commit: pr.MergeSHA})
		}
	}
	return st
}
