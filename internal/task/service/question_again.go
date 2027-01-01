package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// askAgainTries is how often the task is read again after another write came first.
const askAgainTries = 3

// AskAgain puts a question that agents closed as no longer needed to the owner once more
// (see task.QuestionDesk). Nobody sorts it: it is not marked for triage.
func (s *TaskService) AskAgain(ctx context.Context, taskID, qid string) (*model.Task, error) {
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	if who.Type != actor.TypeUser {
		return nil, errx.Forbidden("only the owner asks a question again")
	}
	st, ok := s.storage.(task.AskedAgainStore)
	if !ok {
		return nil, fmt.Errorf("this storage cannot ask a question again")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	for range askAgainTries {
		t, err := s.storage.FindByID(ctx, oid)
		if err != nil {
			return nil, err
		}
		q, err := t.AskAgain(qid, whoName(who), utc.Now())
		if err != nil {
			return nil, err
		}
		added, err := st.AddAskedAgain(ctx, oid, t.QuestionSeq, &q)
		if err != nil && !maybeStored(err) {
			return nil, err
		}
		if err == nil && !added {
			continue
		}
		ctx = answerby.PastRequest(ctx) // the question may be stored, also when the caller is gone
		fresh, readErr := s.reread(ctx, t)
		s.publishAnswered(ctx, fresh, []model.Question{q})
		if err != nil {
			return nil, err
		}
		return fresh, readErr
	}
	return nil, errx.Conflict("the task's questions keep changing: try again")
}
