package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// WithdrawMergeQuestions answers as moot the open questions, named by id, that asked for a
// merge that was not ready any more once they were stored. An answer given meanwhile stays.
func (s *TaskService) WithdrawMergeQuestions(ctx context.Context, id bson.ObjectID, questions []string, why string) error {
	st, err := s.questions()
	if err != nil {
		return err
	}
	t, err := s.storage.FindByID(ctx, id)
	if err != nil {
		return err
	}
	var ended []model.Question
	for i := range t.Questions {
		q := t.Questions[i]
		if !slices.Contains(questions, q.ID) || !q.WaitsForOwner() {
			continue
		}
		now := utc.Now()
		q.Answer, q.AnsweredWith, q.AnsweredAt = model.CleanQuestionText("Withdrawn: "+why), model.AnswerMoot, &now
		var refused *errx.Error
		switch err = st.CloseMergeQuestion(ctx, id, q.ID, q.Answer, now); {
		case errors.As(err, &refused) && refused.Kind() == errx.KindConflict:
		case err != nil:
			return fmt.Errorf("withdraw question %s of %s: %w", q.ID, t.Key, err)
		default:
			ended = append(ended, q)
		}
	}
	if len(ended) == 0 {
		return nil
	}
	if t, err = s.storage.FindByID(ctx, id); err != nil {
		return err
	}
	s.publishAnswered(ctx, t, ended)
	return nil
}
