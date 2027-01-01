package service

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// triageStartTimeout bounds the start of the sorting inside an ask_owner call;
// past it the questions go to the owner at once.
const triageStartTimeout = 3 * time.Second

// SetQuestionTriage turns the sorting of agents' questions on. Without it (the
// default) every question goes straight to the owner.
func (s *TaskService) SetQuestionTriage(t task.QuestionTriage) { s.triage = t }

// markForTriage marks the open questions of agents to sort. Never sorted: code's own (Ref),
// approvals and publishing, disagreements of two models, all for the owner alone, and merges:
// those are checked when asked, and can be withdrawn or ended only while not sorted.
func (s *TaskService) markForTriage(who actor.Actor, qs []model.Question) {
	if s.triage == nil || who.Type != actor.TypeAgent {
		return
	}
	for i := range qs {
		if q := &qs[i]; q.Open() && q.Ref == "" && len(q.Commits) == 0 && q.Publish == nil && q.MergePR == nil && len(q.Positions) == 0 {
			q.Triage = &model.QuestionTriage{State: model.TriagePending, At: q.AskedAt}
		}
	}
}

// startTriage starts the sorting of the marked questions. If it cannot start
// they go to the owner now; if even that write fails, the sweep in the waiter
// frees them later. qs is updated to what was stored.
func (s *TaskService) startTriage(ctx context.Context, taskID bson.ObjectID, qs []model.Question) {
	var ids []string
	for i := range qs {
		if qs[i].InTriage() {
			ids = append(ids, qs[i].ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, triageStartTimeout)
	defer cancel()
	err := s.triage.StartTriage(sctx, taskID.Hex(), ids)
	if err == nil {
		return
	}
	logctx.L(ctx, s.log).Warn("question triage not started, the questions go to the owner", zap.String("taskID", taskID.Hex()), zap.Error(err))
	st, err := s.questions()
	if err != nil {
		return
	}
	// The caller may have hung up by now; the questions must still arrive.
	wctx, stop := context.WithTimeout(answerby.PastRequest(ctx), triageStartTimeout)
	defer stop()
	for i := range qs {
		if !qs[i].InTriage() {
			continue
		}
		to := &model.QuestionTriage{State: model.TriageOwner, Decision: model.TriageSkipped, Reason: "the sorting could not be started", At: utc.Now()}
		if _, err := st.SettleQuestionTriage(wctx, taskID, qs[i].ID, to); err != nil {
			logctx.L(ctx, s.log).Warn("question left in triage, the sweep will free it", zap.String("question", qs[i].ID), zap.Error(err))
			continue
		}
		qs[i].Triage = to
	}
}

// SettleTriage ends the triage of one question (see
// storage.SettleQuestionTriage) and returns the question as it is stored
// afterwards, whoever settled it. Open pages and the badge refresh.
func (s *TaskService) SettleTriage(ctx context.Context, taskID, qid string, to *model.QuestionTriage) (*model.Question, error) {
	st, err := s.questions()
	if err != nil {
		return nil, err
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	won, err := st.SettleQuestionTriage(ctx, oid, qid, to)
	if err != nil {
		return nil, err
	}
	fresh, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	s.healMootQuestions(ctx, fresh) // its task may be cancelled since it was asked
	q := findQuestion(fresh, qid)
	if q == nil {
		return nil, fmt.Errorf("question %s is not on the task", qid)
	}
	if won {
		s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh, "questions")
	}
	return q, nil
}

// TellReturned sends the asking session the reason its question came back.
func (s *TaskService) TellReturned(ctx context.Context, taskID, qid string) error {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	q := findQuestion(t, qid)
	if q == nil || !q.Returned() {
		return nil
	}
	notify(actor.WithOwner(ctx, q.OwnerID), s.watcher, task.Change{TaskID: oid, Kind: task.ChangeReturned, SessionID: q.SessionID, Text: returnedText(t.Key, q)})
	return nil
}

// returnedText is what the agent reads. It says who decided, so the agent does
// not take a model's sorting for the owner's word.
func returnedText(key string, q *model.Question) string {
	text := key + " " + q.ID + " did not go to the owner (sorted automatically, this is not the owner's answer): " + q.Triage.Reason
	if q.Triage.Decision == model.TriageDuplicate {
		text += fmt.Sprintf(" The same question is open as %s %s: get_task %s shows its answer when it comes; closed as moot, it has none: ask again.", q.Triage.DuplicateTask, q.Triage.DuplicateID, q.Triage.DuplicateTask)
	}
	return text + " Continue with your recommendation as the default until you know better, and say in your report what you chose. A step only the owner may decide (money, lost data, anything public, access) still waits for the owner."
}
