package service

import (
	"cmp"
	"context"
	"fmt"
	"strings"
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

// maxAnswerLine cuts one answer inside the message the agent gets; the whole
// answer stays on the task (get_task) and the message says so by ending in "…".
const maxAnswerLine = 800

// AnswerQuestion records the owner's answer to one question (see
// task.QuestionDesk); it is AnswerQuestions with one item.
func (s *TaskService) AnswerQuestion(ctx context.Context, taskID, questionID, answer string, accept bool) (*model.Task, *model.Question, error) {
	fresh, done, err := s.AnswerQuestions(ctx, taskID, []task.QuestionAnswer{{QuestionID: questionID, Answer: answer, Accept: accept}})
	if err != nil {
		return nil, nil, err
	}
	return fresh, &done[0], nil
}

// AnswerQuestions records the owner's answers (see task.QuestionDesk). Only a
// user actor answers: an agent answering its own question would be the
// decision the question exists to hand to a person.
//
// Every answer is checked before the first one is stored, so a typo in the
// third does not leave the first two half done. Afterwards the agents are
// told: one message per asking session, listing that session's answers
// (answerChanges). Answers an agent recorded at creation (ask_owner with
// "answer") never come through here, so they are never sent back to it.
func (s *TaskService) AnswerQuestions(ctx context.Context, taskID string, answers []task.QuestionAnswer) (*model.Task, []model.Question, error) {
	st, err := s.questions()
	if err != nil {
		return nil, nil, err
	}
	if who := actor.FromContext(ctx, tenant.MustGet(ctx)); who.Type != actor.TypeUser {
		return nil, nil, errx.Forbidden("only the owner answers questions")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, nil, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, nil, err
	}
	if len(answers) == 0 {
		return nil, nil, errx.Validation("write an answer, or accept the recommendation")
	}
	ready, err := prepareAnswers(t, answers)
	if err != nil {
		return nil, nil, err
	}
	if err = s.startPublish(ctx, taskID, ready); err != nil {
		return nil, nil, err
	}
	var stored, told []model.Question
	at := utc.Now()
	for i := range ready {
		r := &ready[i]
		q := r.q // the question as asked; carry the stored answer for the message
		q.Answer, q.AnsweredWith, q.AnsweredAt = r.answer, r.with, &at
		if t, err = s.answerWithScenario(ctx, t, &q, func(w *model.ScenarioWrite) error {
			return st.AnswerQuestion(ctx, oid, q.ID, q.Answer, q.AnsweredWith, at, w)
		}); err != nil {
			if maybeStored(err) {
				told = append(told, q)
			}
			break
		}
		stored, told = append(stored, q), append(told, q)
	}
	ctx = answerby.PastRequest(ctx) // what is stored is told, also when the caller is gone
	// Tell the agents about what was stored even if a later one failed.
	fresh, readErr := s.reread(ctx, t)
	for _, c := range answerChanges(t.Key, oid, foundStored(fresh, stored, told)) {
		notify(ctx, s.watcher, c)
	}
	if len(told) > 0 {
		s.publishAnswered(ctx, fresh, told)
	}
	if err = cmp.Or(err, readErr); err != nil {
		return nil, nil, err
	}
	done := make([]model.Question, 0, len(ready))
	for i := range ready {
		done = append(done, *findQuestion(fresh, ready[i].q.ID))
	}
	return fresh, done, nil
}

// readyAnswer is a validated answer: the question as it was, the final text
// and how it was given.
type readyAnswer struct {
	q      model.Question
	answer string
	with   string
}

// prepareAnswers resolves each answer to its question and text, or fails
// with a message a person can act on, before anything is stored.
func prepareAnswers(t *model.Task, answers []task.QuestionAnswer) ([]readyAnswer, error) {
	seen := map[string]bool{}
	out := make([]readyAnswer, 0, len(answers))
	for _, a := range answers {
		q := findQuestion(t, a.QuestionID)
		if q == nil {
			return nil, errx.NotFound("no question " + a.QuestionID + " on this task")
		}
		switch {
		case q.InTriage():
			return nil, errx.Conflict("question " + q.ID + " is still being sorted: try again in a few minutes")
		case q.Returned():
			return nil, errx.Conflict("question " + q.ID + " went back to the agent, which continues with its recommendation")
		}
		if seen[q.ID] {
			return nil, errx.Validation("question " + q.ID + " is answered twice in one request")
		}
		seen[q.ID] = true
		with := model.AnswerOwn
		text := model.CleanQuestionText(a.Answer)
		if a.Accept {
			if q.Recommended == "" {
				return nil, errx.Validation("this question has no recommendation: write an answer")
			}
			text, with = q.Recommended, model.AnswerRecommended
		}
		switch {
		case text == "":
			return nil, errx.Validation("write an answer, or accept the recommendation")
		case utf8.RuneCountInString(text) > model.MaxQuestionAnswerChars:
			return nil, errx.Validation(fmt.Sprintf("the answer is at most %d characters", model.MaxQuestionAnswerChars))
		}
		out = append(out, readyAnswer{q: *q, answer: text, with: with})
	}
	return out, nil
}

// answerChanges builds the changes the agents are told about: one per
// asking session, in the order the sessions first appear. The text lists
// each answer as "<KEY> <Qn> answered: <answer>"; one that is not the owner's says so.
func answerChanges(key string, taskID bson.ObjectID, qs []model.Question) []task.Change {
	var order []string
	lines := map[string][]string{}
	for i := range qs {
		sid := qs[i].SessionID
		if _, ok := lines[sid]; !ok {
			order = append(order, sid)
		}
		how := " answered: "
		if qs[i].AnsweredWith == model.AnswerAgreed {
			how = " answered by two models that agree: "
		}
		lines[sid] = append(lines[sid], key+" "+qs[i].ID+how+clipRunes(qs[i].Answer, maxAnswerLine))
	}
	out := make([]task.Change, 0, len(order))
	for _, sid := range order {
		out = append(out, task.Change{TaskID: taskID, Kind: task.ChangeAnswer, SessionID: sid, Text: strings.Join(lines[sid], "\n")})
	}
	return out
}

// clipRunes cuts s to n runes and marks the cut.
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
