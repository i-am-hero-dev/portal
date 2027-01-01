package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// SetLabelLooks has l label the pull requests that are opened or pushed; call it before use.
func (s *Service) SetLabelLooks(l delivery.LabelLooks) { s.labels = l }

// lookAtLabels asks for the labels after an event of a pull request of the task's branch.
// Only these events: a "labeled" one would follow from its own labels.
func (s *Service) lookAtLabels(ctx context.Context, action string, taskID bson.ObjectID) {
	if s.labels == nil || taskID.IsZero() || !slices.Contains([]string{"opened", "reopened", "synchronize"}, action) {
		return
	}
	if err := s.labels.Look(ctx, tenant.Get(ctx), taskID); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: the tier labels are not looked at", zap.String("task_id", taskID.Hex()), zap.Error(err))
	}
}

// readTasks asks for the tasks that have a commit in the pull request. A label event says
// nothing of the commits, and asks only for what a lost or failed read left undone.
func (s *Service) readTasks(ctx context.Context, action string, projectID bson.ObjectID, projectKey string, rec *model.PR) error {
	if action == "labeled" || action == "unlabeled" {
		return s.prTasks.ReadIfNew(ctx, projectID, projectKey, rec)
	}
	return s.prTasks.Read(ctx, projectID, projectKey, rec)
}
