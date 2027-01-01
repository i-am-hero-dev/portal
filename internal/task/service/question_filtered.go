package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ task.FilteredQuestions = (*TaskService)(nil)

// ListReturnedQuestions returns the unfinished tasks with a returned question
// (see task.FilteredQuestions).
func (s *TaskService) ListReturnedQuestions(ctx context.Context) ([]*model.Task, error) {
	st, err := s.questions()
	if err != nil {
		return nil, err
	}
	return st.ListWithReturnedQuestions(ctx)
}

// TakeQuestion puts a returned question into the owner's list (see
// task.FilteredQuestions). The agent is not told: it goes on with its
// recommendation either way, and gets the answer as for any question.
func (s *TaskService) TakeQuestion(ctx context.Context, taskID, questionID string) error {
	st, err := s.questions()
	if err != nil {
		return err
	}
	if who := actor.FromContext(ctx, tenant.MustGet(ctx)); who.Type != actor.TypeUser {
		return errx.Forbidden("only the owner takes a question back from the agent")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	if model.IsClosed(t.Status) {
		return errx.Conflict(t.Key + " is closed by now: reopen it to answer its question")
	}
	if findQuestion(t, questionID) == nil {
		return errx.NotFound("no question " + questionID + " on this task")
	}
	won, err := st.TakeReturnedQuestion(ctx, oid, questionID, utc.Now())
	if err != nil {
		return err
	}
	if !won {
		return errx.Conflict(t.Key + " " + questionID + " is not with the agent any more: reload the page")
	}
	fresh, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh, "questions")
	return nil
}
