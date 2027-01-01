package handlers

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// TaskKeys finds a batch of task keys in the runner's tenant.
type TaskKeys interface {
	TaskStatesByRefs(ctx context.Context, refs []string) (map[string]*taskmodel.Task, error)
	// EndedReviews returns those of the reviews that were started and are over.
	EndedReviews(ctx context.Context, ids []bson.ObjectID) ([]bson.ObjectID, error)
}

// SetTaskKeys enables task state reporting for the runner's sweep.
func (h *Handler) SetTaskKeys(t TaskKeys) { h.taskKeys = t }

// TaskPRStates reads delivery PR states for a batch of tasks.
type TaskPRStates interface {
	PRStates(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]TaskPRState, error)
}

// TaskPRState is what GitHub told the hub of a task's PRs.
type TaskPRState struct {
	Closed bool                 // it has PRs, all closed without a merge
	Merged []proto.MergedBranch // the merged ones
}

// mergedBranches tells the runner which branches of the run's task are merged.
// Unreadable, the run goes on from its branch as git alone sees it.
func (h *Handler) mergedBranches(ctx context.Context, r *model.Run) []proto.MergedBranch {
	if h.prs == nil || len(r.Repos) == 0 || r.Review != nil {
		return nil
	}
	states, err := h.prs.PRStates(ctx, []bson.ObjectID{r.TaskID})
	if err != nil {
		logctx.L(ctx, h.log).Warn("merged branches of the run's task", zap.String("task", r.TaskKey), zap.Error(err))
	}
	return states[r.TaskID].Merged
}

// SetTaskPRStates enables PR state reporting: for the runner's sweep and for
// the commit a run starts from.
func (h *Handler) SetTaskPRStates(p TaskPRStates) { h.prs = p }

// maxReviewTrees bounds the reviews one hello asks about.
const maxReviewTrees = 100

// endedReviews returns which of the reported reviews are over. Unreadable, none is, so
// their worktrees stay.
func (h *Handler) endedReviews(ctx context.Context, reported []string) []string {
	if h.taskKeys == nil || len(reported) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0, len(reported))
	for _, r := range reported[:min(len(reported), maxReviewTrees)] {
		if id, err := bson.ObjectIDFromHex(r); err == nil {
			ids = append(ids, id)
		}
	}
	ended, err := h.taskKeys.EndedReviews(ctx, ids)
	if err != nil {
		logctx.L(ctx, h.log).Warn("reviews of runner worktrees", zap.Error(err))
		return nil
	}
	out := make([]string, 0, len(ended))
	for _, id := range ended {
		out = append(out, id.Hex())
	}
	return out
}

// folderStates batches all reported task keys, then looks up those tasks'
// deliveries. An unreadable task or delivery is left out so its folder stays.
func (h *Handler) folderStates(ctx context.Context, folders []model.FolderStatus) (closed, prs map[string]string, merged map[string][]proto.MergedBranch) {
	if h.taskKeys == nil || len(folders) == 0 {
		return nil, nil, nil
	}
	keys := make([]string, 0, len(folders))
	seen := make(map[string]bool, len(folders))
	for _, folder := range folders {
		if folder.TaskKey != "" && !seen[folder.TaskKey] {
			seen[folder.TaskKey] = true
			keys = append(keys, folder.TaskKey)
		}
	}
	if len(keys) == 0 {
		return nil, nil, nil
	}
	tasks, err := h.taskKeys.TaskStatesByRefs(ctx, keys)
	if err != nil {
		logctx.L(ctx, h.log).Debug("tasks of runner folders", zap.Error(err))
		return nil, nil, nil
	}
	var states map[bson.ObjectID]TaskPRState
	if h.prs != nil && len(tasks) > 0 {
		ids := make([]bson.ObjectID, 0, len(tasks))
		for _, t := range tasks {
			ids = append(ids, t.ID)
		}
		states, err = h.prs.PRStates(ctx, ids)
		if err != nil {
			logctx.L(ctx, h.log).Debug("deliveries of runner folders", zap.Error(err))
			states = nil
		}
	}
	closed, prs, merged = make(map[string]string), make(map[string]string), make(map[string][]proto.MergedBranch)
	for ref, t := range tasks {
		if taskmodel.IsClosed(t.Status) {
			closed[ref] = t.Status
		}
		if states[t.ID].Closed {
			prs[ref] = "closed"
		}
		if m := states[t.ID].Merged; len(m) > 0 {
			merged[ref] = m
		}
	}
	return closed, prs, merged
}
