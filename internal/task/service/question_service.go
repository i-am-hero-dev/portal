package service

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ task.QuestionDesk = (*TaskService)(nil)

// questionStore is the storage side of questions; the Mongo storage has it
// (kept off task.Storage so its mocks stay as they are).
type questionStore interface {
	AddQuestions(ctx context.Context, taskID bson.ObjectID, prevSeq int, qs []model.Question, seq int, w *model.ScenarioWrite) error
	AnswerQuestion(ctx context.Context, taskID bson.ObjectID, qid, answer, with string, at time.Time, w *model.ScenarioWrite) error
	SettleQuestion(ctx context.Context, taskID bson.ObjectID, qid string, a *model.SettledAnswer, with string, at time.Time, w *model.ScenarioWrite) error
	CloseCancelledQuestion(ctx context.Context, taskID bson.ObjectID, qid, answer, reason string, at time.Time) error
	CloseSplitOffer(ctx context.Context, taskID bson.ObjectID, qid, answer string, at time.Time) error
	CloseMergeQuestion(ctx context.Context, taskID bson.ObjectID, qid, answer string, at time.Time) error
	ListWithOpenQuestions(ctx context.Context) ([]*model.Task, error)
	CountOpenQuestions(ctx context.Context) (int, error)
	SettleQuestionTriage(ctx context.Context, taskID bson.ObjectID, qid string, to *model.QuestionTriage) (bool, error)
	TakeReturnedQuestion(ctx context.Context, taskID bson.ObjectID, qid string, at time.Time) (bool, error)
	ListWithReturnedQuestions(ctx context.Context) ([]*model.Task, error)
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
	added, err := newQuestions(t, items, who, utc.Now())
	if err != nil {
		return nil, nil, err
	}
	if err = s.checkPublish(ctx, t, added); err != nil {
		return nil, nil, err
	}
	s.markForTriage(who, added)
	if owner := actor.Owner(ctx); owner != tenant.Get(ctx) {
		for i := range added {
			added[i].OwnerID = owner
		}
	}
	decided := signDecided(ctx, t.WithDecisions(added, who.ID, whoName(who), utc.Now()))
	if err = st.AddQuestions(ctx, oid, t.QuestionSeq, added, t.QuestionSeq+len(added), decided); err != nil && !maybeStored(err) {
		return nil, nil, err
	}
	ctx = answerby.PastRequest(ctx) // the questions are stored, also when the caller is gone
	if err == nil {
		s.startTriage(ctx, oid, added)
	}
	fresh, readErr := s.reread(ctx, t)
	s.publishAnswered(ctx, fresh, added)
	if err = cmp.Or(err, readErr); err != nil {
		return nil, nil, err
	}
	return fresh, added, nil
}

// newQuestions validates items and numbers them after the task's last id.
func newQuestions(t *model.Task, items []task.QuestionInput, who actor.Actor, now time.Time) ([]model.Question, error) {
	switch {
	case len(items) == 0:
		return nil, errx.Validation("ask at least one question")
	case len(items) > model.MaxQuestionsPerAsk:
		return nil, errx.Validation(fmt.Sprintf("at most %d questions at once", model.MaxQuestionsPerAsk))
	case len(t.Questions)+len(items) > model.MaxQuestions:
		return nil, errx.Validation(fmt.Sprintf("a task holds at most %d questions; put the rest in the description", model.MaxQuestions))
	}
	out := make([]model.Question, 0, len(items))
	for i := range items {
		in := &items[i]
		q := model.Question{
			ID:          fmt.Sprintf("Q%d", t.QuestionSeq+i+1),
			Text:        model.CleanQuestionText(in.Text),
			Why:         model.CleanQuestionText(in.Why),
			Recommended: model.CleanQuestionText(in.Recommended),
			Tried:       model.CleanQuestionText(in.Tried),
			AskedBy:     whoName(who),
			AskedAt:     now,
			SessionID:   strings.TrimSpace(in.SessionID),
			Ref:         in.Ref,
			Commits:     in.Commits,
			Publish:     in.Publish,
			MergePR:     in.MergePR,
			Positions:   in.Positions,
			OwnerHands:  model.CleanQuestionText(in.OwnerHands),
			Kind:        in.Kind,
			Replaces:    strings.TrimSpace(in.Replaces),
		}
		if a := model.CleanQuestionText(in.Answer); a != "" {
			q.Answer, q.AnsweredWith, q.AnsweredAt = a, model.AnswerChat, &now
			q.RecordedBy = in.RecordedBy
			if len(q.Positions) > 0 {
				q.AnsweredWith = model.AnswerAgreed
			}
		}
		label := fmt.Sprintf("question %d", i+1)
		switch {
		case q.Text == "":
			return nil, errx.Validation(label + ": the text is empty")
		case utf8.RuneCountInString(q.Text) > model.MaxQuestionChars:
			return nil, errx.Validation(fmt.Sprintf("%s: at most %d characters", label, model.MaxQuestionChars))
		case utf8.RuneCountInString(q.Why) > model.MaxQuestionWhyChars:
			return nil, errx.Validation(fmt.Sprintf("%s: why is at most %d characters", label, model.MaxQuestionWhyChars))
		case utf8.RuneCountInString(q.Tried) > model.MaxQuestionTriedChars:
			return nil, errx.Validation(fmt.Sprintf("%s: tried is at most %d characters", label, model.MaxQuestionTriedChars))
		case utf8.RuneCountInString(q.Recommended) > model.MaxRecommendedChars:
			return nil, errx.Validation(fmt.Sprintf("%s: the recommendation is at most %d characters", label, model.MaxRecommendedChars))
		case utf8.RuneCountInString(q.Answer) > model.MaxQuestionAnswerChars:
			return nil, errx.Validation(fmt.Sprintf("%s: the answer is at most %d characters", label, model.MaxQuestionAnswerChars))
		case utf8.RuneCountInString(q.OwnerHands) > model.MaxOwnerHandsChars:
			return nil, errx.Validation(fmt.Sprintf("%s: owner_hands is at most %d characters", label, model.MaxOwnerHandsChars))
		case len(q.Commits) > model.MaxQuestionCommits:
			return nil, errx.Validation(fmt.Sprintf("%s: at most %d commits", label, model.MaxQuestionCommits))
		case len(q.Commits) > 0 && (q.Recommended == "" || q.Answer != ""):
			return nil, errx.Validation(label + ": commits go with an open question whose recommended answer approves them")
		case len(q.SessionID) > model.MaxSessionIDChars:
			return nil, errx.Validation(fmt.Sprintf("session_id is at most %d characters", model.MaxSessionIDChars))
		}
		if err := checkReplaces(t, &q, who); err != nil {
			return nil, err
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
