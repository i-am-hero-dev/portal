// Package service — description_history.go records and lists edits of task
// descriptions, so a user can see (and undo by hand) what an agent rewrote.
package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// recordDescriptionChange stores the previous description after a
// successful update. Best-effort: the task edit already happened, so a
// failure here is logged rather than returned.
func (s *TaskService) recordDescriptionChange(ctx context.Context, t *model.Task, previous string) {
	if s.descHistory == nil || previous == t.Description {
		return
	}
	tenantID := tenant.MustGet(ctx)
	who := actor.FromContext(ctx, tenantID)
	change := &model.DescriptionChange{
		TenantID:   tenantID,
		TaskID:     t.ID,
		Previous:   previous,
		Current:    t.Description,
		ChangedBy:  who.ID,
		AuthorType: string(who.Type),
		AuthorName: who.Name,
	}
	if err := s.descHistory.Create(ctx, change); err != nil {
		logctx.L(ctx, s.log).Warn("record description change failed", zap.Error(err), zap.String("key", t.Key))
	}
}

// DescriptionHistory lists edits of the task description, newest first.
// The task lookup enforces tenant access before history is read.
func (s *TaskService) DescriptionHistory(ctx context.Context, taskID string) ([]*model.DescriptionChange, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	if _, err := s.storage.FindByID(ctx, oid); err != nil {
		return nil, err
	}
	if s.descHistory == nil {
		return []*model.DescriptionChange{}, nil
	}
	return s.descHistory.FindByTaskID(ctx, oid)
}
