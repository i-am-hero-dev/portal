package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
)

// CloseSplitOffers answers the open tier-split questions of a task as moot,
// with why as the reason shown on the task. It is for the system, which has
// decided the matter itself (the strictest tier was applied) and so must take
// the question off the owner's list without the owner's answer. Without an
// open split question it does nothing, so it can be repeated. Of a cancelled task it
// closes only what the cancel does, with that reason.
func (s *TaskService) CloseSplitOffers(ctx context.Context, taskID, why string) error {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	s.closeMootQuestions(ctx, t, why)
	return nil
}
