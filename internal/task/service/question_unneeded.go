package service

import (
	"cmp"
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

// CloseUnneeded closes open questions that two models found no longer needed (see
// task.QuestionDesk). It is no answer: unlike SettleQuestions it writes no scenario and
// tells no session. Only the change of the task is announced, which ends its hold.
func (s *TaskService) CloseUnneeded(ctx context.Context, taskID string, ends []task.QuestionSettled) (*model.Task, error) {
	st, ok := s.storage.(task.UnneededCloser)
	if !ok {
		return nil, fmt.Errorf("this storage cannot close questions")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	by, at := whoName(actor.FromContext(ctx, tenant.MustGet(ctx))), utc.Now()
	closes, err := preparedEnds(t, ends, by)
	if err != nil {
		return nil, err
	}
	stored, told := 0, false
	for i := range closes {
		if err = st.CloseUnneeded(ctx, oid, ends[i].QuestionID, &closes[i], at); err != nil {
			told = told || maybeStored(err)
			if stored > 0 {
				err = fmt.Errorf("%d of %d questions are closed, up to %s: %w", stored, len(closes), ends[stored-1].QuestionID, err)
			}
			break
		}
		stored, told = stored+1, true
	}
	if !told {
		return nil, err
	}
	ctx = answerby.PastRequest(ctx) // what is stored is told, also when the caller is gone
	fresh, readErr := s.reread(ctx, t)
	s.QuestionsChanged(ctx, fresh)
	if err = cmp.Or(err, readErr); err != nil {
		return nil, err
	}
	return fresh, nil
}

// preparedEnds checks every question before the first one is closed.
func preparedEnds(t *model.Task, ends []task.QuestionSettled, by string) ([]model.SettledAnswer, error) {
	if t.Status == model.StatusCancelled {
		return nil, errx.Conflict(t.Key + " is cancelled: that says what becomes of its questions")
	}
	given := make([]task.QuestionAnswer, len(ends))
	for i := range ends {
		given[i] = task.QuestionAnswer{QuestionID: ends[i].QuestionID, Answer: ends[i].Answer}
		q := t.Question(ends[i].QuestionID)
		if q == nil {
			continue // prepareAnswers refuses it
		}
		if err := q.MayEnd(ends[i].Kind); err != nil {
			return nil, err
		}
		if len(ends[i].Positions) != 2 {
			return nil, errx.Validation(q.ID + ": two models close a question, give the comments of both")
		}
	}
	ready, err := prepareAnswers(t, given)
	if err != nil {
		return nil, err
	}
	out := make([]model.SettledAnswer, len(ready))
	for i := range ready {
		out[i] = model.SettledAnswer{Answer: ready[i].answer, Positions: ready[i].q.WithPositions(ends[i].Positions), By: by} //nolint:gosec // false positive: prepareAnswers gives one for each answer, or an error
	}
	return out, nil
}
