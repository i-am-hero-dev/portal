package service

import (
	"cmp"
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// closeQuestionsOfCancel answers as moot the questions that the cancel of t left without
// a reader (model.Task.CancelMoot). Like closeMootQuestions it does not go through
// AnswerQuestions: nobody decided anything, so nothing follows from it. What was not
// written is tried again by the next read or update (healMootQuestions).
func (s *TaskService) closeQuestionsOfCancel(ctx context.Context, t *model.Task) {
	ids := t.CancelMoot()
	if len(ids) == 0 {
		return
	}
	st, err := s.questions()
	if err != nil {
		logctx.L(ctx, s.log).Warn("cannot close the questions of a cancelled task", zap.String("key", t.Key), zap.Error(err))
		return
	}
	now, answer := utc.Now(), "Task cancelled: "+cmp.Or(t.CancelReason, "no reason given")
	for _, id := range ids {
		if err := st.CloseCancelledQuestion(ctx, t.ID, id, answer, t.CancelReason, now); err != nil {
			logctx.L(ctx, s.log).Warn("could not close a question of a cancelled task", zap.String("key", t.Key), zap.String("question", id), zap.Error(err))
			continue
		}
		q := t.Question(id) // the caller's copy shows it closed too
		q.Answer, q.AnsweredWith, q.AnsweredAt = answer, model.AnswerMoot, &now
		t.Rev++ // as the store did; after another writer it is too low and the next guarded write is refused
	}
}

// cancelledMeanwhile closes the questions of the cancel when that is why a write of
// closeMootQuestions was refused: its caller had read the task before.
func (s *TaskService) cancelledMeanwhile(ctx context.Context, id bson.ObjectID) {
	t, err := s.storage.FindByID(ctx, id)
	if err != nil {
		logctx.L(ctx, s.log).Warn("could not read a task again to close its questions", zap.String("task", id.Hex()), zap.Error(err))
		return
	}
	s.closeQuestionsOfCancel(ctx, t) // nothing when it is not cancelled
}
