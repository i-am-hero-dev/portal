package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// CloseCancelledQuestion holds only while the task is cancelled for the reason, as in MongoDB.
func (s *qaStore) CloseCancelledQuestion(ctx context.Context, id bson.ObjectID, qid, answer, reason string, at time.Time) error {
	if f := s.beforeMoot; f != nil {
		s.beforeMoot = nil
		f()
	}
	if t := s.tasks[id]; t.Status != taskmodel.StatusCancelled || t.CancelReason != reason {
		return task.ErrTaskNotFound
	}
	return s.AnswerQuestion(ctx, id, qid, answer, taskmodel.AnswerMoot, at, nil)
}

func cancel(t *testing.T, svc *TaskService, id bson.ObjectID) *taskmodel.Task {
	t.Helper()
	status, why := taskmodel.StatusCancelled, "duplicate"
	got, err := svc.Update(testCtx(), id.Hex(), &task.UpdateInput{Status: &status, Reason: &why})
	require.NoError(t, err)
	return got
}

func TestCancel_TheOwnerWasFaster(t *testing.T) {
	tk := qaTask("DEMO-1", "todo", ownerQ("Q1", "Blue?"), ownerQ("Q2", "Round?"))
	svc, st, _ := newQAService(t, tk)
	st.beforeMoot = func() {
		require.NoError(t, st.AnswerQuestion(testCtx(), tk.ID, "Q1", "Blue", taskmodel.AnswerOwn, utc.Now(), nil))
	}
	cancel(t, svc, tk.ID)
	qs := st.tasks[tk.ID].Questions
	assert.Equal(t, [2]string{"Blue", taskmodel.AnswerOwn}, [2]string{qs[0].Answer, qs[0].AnsweredWith})
	assert.Equal(t, [2]string{"Task cancelled: duplicate", taskmodel.AnswerMoot}, [2]string{qs[1].Answer, qs[1].AnsweredWith})
	require.Error(t, st.AnswerQuestion(testCtx(), tk.ID, "Q2", "Yes", taskmodel.AnswerOwn, utc.Now(), nil), "the owner is later")
}

func TestCancel_ALostWriteHeals(t *testing.T) {
	tk := qaTask("DEMO-1", "todo", ownerQ("Q1", "Blue?"))
	svc, st, _ := newQAService(t, tk)
	w := &recWatcher{}
	svc.watcher = w
	st.failAnswers = 1
	assert.True(t, cancel(t, svc, tk.ID).Questions[0].Open(), "the cancel stands all the same")
	got, err := svc.GetByID(testCtx(), tk.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, "Task cancelled: duplicate", got.Questions[0].Answer)
	assert.Equal(t, got.Questions, st.tasks[tk.ID].Questions)
	require.Len(t, w.got, 1, "no session is told of an answer")
	assert.Equal(t, task.ChangeStatus, w.got[0].Kind)
}

func TestCancel_AfterTheTriage(t *testing.T) {
	q := ownerQ("Q1", "Blue?")
	q.Triage = &taskmodel.QuestionTriage{State: taskmodel.TriagePending}
	tk := qaTask("DEMO-1", "todo", q)
	svc, st, _ := newQAService(t, tk)
	require.True(t, cancel(t, svc, tk.ID).Questions[0].InTriage())
	got, err := svc.SettleTriage(testCtx(), tk.ID.Hex(), "Q1", &taskmodel.QuestionTriage{State: taskmodel.TriageOwner})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.AnswerMoot, got.AnsweredWith, "it never reaches the owner")
	assert.Equal(t, taskmodel.AnswerMoot, st.tasks[tk.ID].Questions[0].AnsweredWith)
}

// The read saw the task cancelled, and it was opened again before the write.
func TestCancel_OpenedAgainMeanwhile(t *testing.T) {
	tk := qaTask("DEMO-1", "todo", ownerQ("Q1", "Blue?"))
	svc, st, _ := newQAService(t, tk)
	st.failAnswers = 1
	cancel(t, svc, tk.ID)
	st.beforeMoot = func() { st.tasks[tk.ID].Status, st.tasks[tk.ID].CancelReason = "todo", "" }
	_, err := svc.GetByID(testCtx(), tk.ID.Hex())
	require.NoError(t, err)
	require.Nil(t, st.beforeMoot, "the write was tried")
	assert.True(t, st.tasks[tk.ID].Questions[0].Open(), "it is the owner's again")
}

// The split offer goes the same way: with the reason, also when the first write is lost
// and the task gets a subtask or its split is settled before anybody reads it.
func TestCancel_TheSplitOffer(t *testing.T) {
	for name, next := range map[string]func(*TaskService, *taskmodel.Task) error{
		"a read":        func(s *TaskService, t *taskmodel.Task) error { _, err := s.GetByID(testCtx(), t.ID.Hex()); return err },
		"a subtask":     func(s *TaskService, t *taskmodel.Task) error { s.mootParentSplit(testCtx(), &t.ID); return nil },
		"a settled one": func(s *TaskService, t *taskmodel.Task) error { return s.CloseSplitOffers(testCtx(), t.ID.Hex(), "x") },
	} {
		t.Run(name, func(t *testing.T) {
			tk := qaTask("DEMO-1", "todo", splitQ("Q1"))
			svc, st, _ := newQAService(t, tk)
			st.failAnswers = 1
			assert.True(t, cancel(t, svc, tk.ID).Questions[0].Open(), "no other words take the place of the reason")
			require.NoError(t, next(svc, tk))
			q := st.tasks[tk.ID].Questions[0]
			assert.Equal(t, [2]string{"Task cancelled: duplicate", taskmodel.AnswerMoot}, [2]string{q.Answer, q.AnsweredWith})
		})
	}
}

// A question is stored between the read and the save of the cancel: the save is refused,
// and the next try counts it.
func TestCancel_AQuestionArrivesMeanwhile(t *testing.T) {
	tk := qaTask("DEMO-1", "todo", ownerQ("Q1", "Blue?"))
	svc, st, _ := newQAService(t, tk)
	save := st.updateFn
	st.updateFn = func(ctx context.Context, tk *taskmodel.Task) error {
		st.updateFn = save
		st.tasks[tk.ID].Questions = append(st.tasks[tk.ID].Questions, ownerQ("Q2", "Round?"))
		return task.ErrTaskChanged
	}
	for _, q := range cancel(t, svc, tk.ID).Questions {
		assert.Equal(t, taskmodel.AnswerMoot, q.AnsweredWith, q.ID)
	}
	h := st.tasks[tk.ID].StatusHistory
	require.NotNil(t, h[len(h)-1].Questions)
	assert.Equal(t, 2, *h[len(h)-1].Questions)
}
