package handlers

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// TaskKeys finds a task of the request's tenant by key (the task service).
type TaskKeys interface {
	GetByKey(ctx context.Context, key string) (*taskmodel.Task, error)
}

// SetTaskKeys enables the task states for the runner's sweep (HERO-168).
func (h *Handler) SetTaskKeys(t TaskKeys) { h.taskKeys = t }

// closedTasks maps the task keys of the reported folders that are done or
// cancelled to that status. A task that cannot be read counts as open, so
// the sweep keeps its folder.
func (h *Handler) closedTasks(ctx context.Context, folders []model.FolderStatus) map[string]string {
	if h.taskKeys == nil || len(folders) == 0 {
		return nil
	}
	out := map[string]string{}
	seen := map[string]bool{}
	for _, f := range folders {
		if f.TaskKey == "" || seen[f.TaskKey] {
			continue
		}
		seen[f.TaskKey] = true
		t, err := h.taskKeys.GetByKey(ctx, f.TaskKey)
		if err != nil {
			h.log.Debug("task of a run folder", zap.String("task", f.TaskKey), zap.Error(err))
			continue
		}
		if t.Status == taskmodel.StatusDone || t.Status == taskmodel.StatusCancelled {
			out[f.TaskKey] = t.Status
		}
	}
	return out
}

// TaskPRStates reads a task's PR state from the delivery records
// ("merged", "closed" or "").
type TaskPRStates interface {
	PRState(ctx context.Context, taskID bson.ObjectID) (string, error)
}

// SetTaskPRStates enables PR states for the sweep (HERO-168 review).
func (h *Handler) SetTaskPRStates(p TaskPRStates) { h.prs = p }

// prStates maps the reported folders' task keys to their PR state, for the
// tasks that have one. An unreadable one is left out (the folder stays).
func (h *Handler) prStates(ctx context.Context, folders []model.FolderStatus) map[string]string {
	if h.prs == nil || h.taskKeys == nil || len(folders) == 0 {
		return nil
	}
	out := map[string]string{}
	seen := map[string]bool{}
	for _, f := range folders {
		if f.TaskKey == "" || seen[f.TaskKey] {
			continue
		}
		seen[f.TaskKey] = true
		t, err := h.taskKeys.GetByKey(ctx, f.TaskKey)
		if err != nil {
			continue
		}
		if st, perr := h.prs.PRState(ctx, t.ID); perr == nil && st != "" {
			out[f.TaskKey] = st
		}
	}
	return out
}
