package service

import (
	"cmp"
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// SettleQuestions records answers that the owner does not give on the page (see
// task.QuestionDesk). Whether two models really agreed is checked by the caller, which
// reads their comments; who may answer the question at all is checked here. Every answer
// is checked before the first one is stored.
func (s *TaskService) SettleQuestions(ctx context.Context, taskID string, answers []task.QuestionSettled) (*model.Task, error) {
	st, err := s.questions()
	if err != nil {
		return nil, err
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	given := make([]task.QuestionAnswer, len(answers))
	for i := range answers {
		given[i] = task.QuestionAnswer{QuestionID: answers[i].QuestionID, Answer: answers[i].Answer}
	}
	ready, err := prepareAnswers(t, given)
	if err != nil {
		return nil, err
	}
	who, at := actor.FromContext(ctx, tenant.MustGet(ctx)), utc.Now()
	by := whoName(who)
	settled := make([]model.SettledAnswer, len(ready))
	for i := range ready {
		q := &ready[i].q
		if q.AnsweredAt != nil {
			return nil, errx.Conflict("question " + q.ID + " is already answered: read it with get_task")
		}
		kind, kerr := q.MaySettle(answers[i].Kind) //nolint:gosec // false positive: prepareAnswers gives one for each answer, or an error
		if kerr != nil {
			return nil, kerr
		}
		a := model.SettledAnswer{Answer: ready[i].answer, Kind: kind, Positions: answers[i].Positions, By: by} //nolint:gosec // false positive: prepareAnswers gives one for each answer, or an error
		ready[i].with = a.With()
		given := *q
		given.AnsweredWith, given.AnsweredAt = ready[i].with, &at
		if err = checkReplaces(t, &given, who); err != nil {
			return nil, err
		}
		a.Positions = q.WithPositions(a.Positions)
		settled[i] = a
	}
	var stored, told []model.Question
	for i := range ready {
		q := ready[i].q
		q.Answer, q.AnsweredWith, q.AnsweredAt = ready[i].answer, ready[i].with, &at
		q.RecordedBy = by
		q.Kind = cmp.Or(settled[i].Kind, q.Kind)
		if len(settled[i].Positions) > 0 {
			q.Positions = settled[i].Positions
		}
		if t, err = s.answerWithScenario(ctx, t, &q, func(w *model.ScenarioWrite) error {
			return st.SettleQuestion(ctx, oid, q.ID, &settled[i], q.AnsweredWith, at, w)
		}); err != nil {
			if maybeStored(err) {
				told = append(told, q)
			}
			break
		}
		stored, told = append(stored, q), append(told, q)
	}
	ctx = answerby.PastRequest(ctx) // what is stored is told, also when the caller is gone
	fresh, readErr := s.reread(ctx, t)
	stored = foundStored(fresh, stored, told)
	for _, c := range answerChanges(t.Key, oid, stored) {
		notify(ctx, s.watcher, c)
	}
	if len(told) > 0 {
		// The hold of the task ends by this event, also when a later answer failed.
		s.publishAnswered(ctx, fresh, told)
	}
	if err = cmp.Or(err, readErr); err != nil {
		return nil, partlyStored(err, stored, told, len(ready))
	}
	return fresh, nil
}
