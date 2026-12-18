package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ task.QuestionDesk = (*TaskService)(nil)

// questionStore is the storage side of questions; the Mongo storage has it
// (kept off task.Storage so its mocks stay as they are).
type questionStore interface {
	AddQuestions(ctx context.Context, taskID bson.ObjectID, prevSeq int, qs []model.Question, seq int) error
	AnswerQuestion(ctx context.Context, taskID bson.ObjectID, qid, answer, with string, at time.Time) error
	ListWithOpenQuestions(ctx context.Context) ([]*model.Task, error)
	CountOpenQuestions(ctx context.Context) (int, error)
}

func (s *TaskService) questions() (questionStore, error) {
	st, ok := s.storage.(questionStore)
	if !ok {
		return nil, fmt.Errorf("this storage cannot keep questions")
	}
	return st, nil
}

// AskQuestions adds questions to a task (see task.QuestionDesk).
func (s *TaskService) AskQuestions(ctx context.Context, taskID string, items []task.QuestionInput) (*model.Task, []model.Question, error) {
	st, err := s.questions()
	if err != nil {
		return nil, nil, err
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, nil, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, nil, err
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	added, err := newQuestions(t, items, whoName(who), utc.Now())
	if err != nil {
		return nil, nil, err
	}
	if err = st.AddQuestions(ctx, oid, t.QuestionSeq, added, t.QuestionSeq+len(added)); err != nil {
		return nil, nil, err
	}
	fresh, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, nil, err
	}
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh)
	return fresh, added, nil
}

// newQuestions validates items and numbers them after the task's last id.
func newQuestions(t *model.Task, items []task.QuestionInput, by string, now time.Time) ([]model.Question, error) {
	switch {
	case len(items) == 0:
		return nil, errx.Validation("ask at least one question")
	case len(items) > model.MaxQuestionsPerAsk:
		return nil, errx.Validation(fmt.Sprintf("at most %d questions at once", model.MaxQuestionsPerAsk))
	case len(t.Questions)+len(items) > model.MaxQuestions:
		return nil, errx.Validation(fmt.Sprintf("a task holds at most %d questions; put the rest in the description", model.MaxQuestions))
	}
	out := make([]model.Question, 0, len(items))
	for i, in := range items {
		q := model.Question{
			ID:          fmt.Sprintf("Q%d", t.QuestionSeq+i+1),
			Text:        model.CleanQuestionText(in.Text),
			Why:         model.CleanQuestionText(in.Why),
			Recommended: model.CleanQuestionText(in.Recommended),
			AskedBy:     by,
			AskedAt:     now,
			SessionID:   strings.TrimSpace(in.SessionID),
			Ref:         in.Ref,
		}
		if a := model.CleanQuestionText(in.Answer); a != "" {
			q.Answer, q.AnsweredWith, q.AnsweredAt = a, model.AnswerChat, &now
		}
		label := fmt.Sprintf("question %d", i+1)
		switch {
		case q.Text == "":
			return nil, errx.Validation(label + ": the text is empty")
		case utf8.RuneCountInString(q.Text) > model.MaxQuestionChars:
			return nil, errx.Validation(fmt.Sprintf("%s: at most %d characters", label, model.MaxQuestionChars))
		case utf8.RuneCountInString(q.Why) > model.MaxQuestionWhyChars:
			return nil, errx.Validation(fmt.Sprintf("%s: why is at most %d characters", label, model.MaxQuestionWhyChars))
		case utf8.RuneCountInString(q.Recommended) > model.MaxRecommendedChars:
			return nil, errx.Validation(fmt.Sprintf("%s: the recommendation is at most %d characters", label, model.MaxRecommendedChars))
		case utf8.RuneCountInString(q.Answer) > model.MaxQuestionAnswerChars:
			return nil, errx.Validation(fmt.Sprintf("%s: the answer is at most %d characters", label, model.MaxQuestionAnswerChars))
		case len(q.SessionID) > model.MaxSessionIDChars:
			return nil, errx.Validation(fmt.Sprintf("session_id is at most %d characters", model.MaxSessionIDChars))
		}
		out = append(out, q)
	}
	return out, nil
}

func findQuestion(t *model.Task, id string) *model.Question {
	for i := range t.Questions {
		if t.Questions[i].ID == id {
			return &t.Questions[i]
		}
	}
	return nil
}

// ListOpenQuestions returns the tasks with open questions.
func (s *TaskService) ListOpenQuestions(ctx context.Context) ([]*model.Task, error) {
	st, err := s.questions()
	if err != nil {
		return nil, err
	}
	return st.ListWithOpenQuestions(ctx)
}

// CountOpenQuestions counts open questions over all tasks.
func (s *TaskService) CountOpenQuestions(ctx context.Context) (int, error) {
	st, err := s.questions()
	if err != nil {
		return 0, err
	}
	return st.CountOpenQuestions(ctx)
}
