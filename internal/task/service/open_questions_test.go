package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// qaStore keeps tasks and their questions in memory, with the question
// methods the Mongo storage has.
type qaStore struct {
	*mockStorage
	tasks map[bson.ObjectID]*taskmodel.Task
	// failAnswers makes the next N answer writes fail, like a database blip.
	failAnswers int
	// beforeMoot runs once, before the next write of CloseCancelledQuestion.
	beforeMoot func()
}

func (s *qaStore) AnswerQuestion(_ context.Context, id bson.ObjectID, qid, answer, with string, at time.Time, _ *taskmodel.ScenarioWrite) error {
	if s.failAnswers > 0 {
		s.failAnswers--
		return errors.New("database unavailable")
	}
	t := s.tasks[id]
	for i := range t.Questions {
		if q := &t.Questions[i]; q.ID == qid && q.Open() {
			q.Answer, q.AnsweredWith, q.AnsweredAt = answer, with, &at
			return nil
		}
	}
	return task.ErrTaskNotFound
}
func (s *qaStore) SettleQuestion(context.Context, bson.ObjectID, string, *taskmodel.SettledAnswer, string, time.Time, *taskmodel.ScenarioWrite) error {
	return nil
}
func (s *qaStore) AddQuestions(context.Context, bson.ObjectID, int, []taskmodel.Question, int, *taskmodel.ScenarioWrite) error {
	return nil
}
func (s *qaStore) ListWithOpenQuestions(context.Context) ([]*taskmodel.Task, error) { return nil, nil }
func (s *qaStore) CountOpenQuestions(context.Context) (int, error)                  { return 0, nil }

func (s *qaStore) SettleQuestionTriage(_ context.Context, id bson.ObjectID, _ string, to *taskmodel.QuestionTriage) (bool, error) {
	s.tasks[id].Questions[0].Triage = to
	return true, nil
}

func (s *qaStore) TakeReturnedQuestion(context.Context, bson.ObjectID, string, time.Time) (bool, error) {
	return false, nil
}
func (s *qaStore) ListWithReturnedQuestions(context.Context) ([]*taskmodel.Task, error) {
	return nil, nil
}

// noteSink records the comments the service writes.
type noteSink struct{ bodies []string }

func (n *noteSink) CreateTyped(_ context.Context, _, body, _ string) (*taskmodel.Comment, error) {
	n.bodies = append(n.bodies, body)
	return &taskmodel.Comment{}, nil
}

func newQAService(t *testing.T, tasks ...*taskmodel.Task) (*TaskService, *qaStore, *noteSink) {
	t.Helper()
	st := &qaStore{tasks: map[bson.ObjectID]*taskmodel.Task{}}
	for _, tk := range tasks {
		st.tasks[tk.ID] = tk
	}
	st.mockStorage = &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			got, ok := st.tasks[id]
			if !ok {
				return nil, task.ErrTaskNotFound
			}
			cp := *got
			cp.Questions = append([]taskmodel.Question(nil), got.Questions...)
			return &cp, nil
		},
		updateFn: func(_ context.Context, tk *taskmodel.Task) error {
			cp := *tk
			cp.Questions = st.tasks[tk.ID].Questions // answers live in the questions store
			st.tasks[tk.ID] = &cp
			return nil
		},
	}
	ps := &mockProjectStorage{findByIDFn: func(_ context.Context, id bson.ObjectID) (*projectmodel.Project, error) {
		return projectWithWorkflow(id), nil
	}}
	svc, _ := newTestService(t, st, ps)
	notes := &noteSink{}
	svc.SetNotes(notes)
	return svc, st, notes
}

func qaTask(key, status string, qs ...taskmodel.Question) *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: key, Title: key, Status: status, Type: "chore", Priority: "medium", Questions: qs}
}

func ownerQ(id, text string) taskmodel.Question {
	return taskmodel.Question{ID: id, Text: text, AskedBy: "agent"}
}

func splitQ(id string) taskmodel.Question {
	return taskmodel.Question{ID: id, Text: "Split it into subtasks?", AskedBy: "system", Ref: taskmodel.SplitRefPrefix + "g1"}
}

// A task with an unanswered owner question stays where it is when someone
// moves it to done, and the error names the question.
func TestUpdate_Done_RefusedWhileAnOwnerQuestionIsOpen(t *testing.T) {
	tk := qaTask("HERO-1", "review", ownerQ("Q1", "Turn the review on in prod?"))
	svc, st, _ := newQAService(t, tk)

	done := "done"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	requireValidation(t, err)
	assert.Contains(t, err.Error(), "Q1")
	assert.Contains(t, err.Error(), "HERO-1", "a list row says which task was refused")
	assert.Less(t, len(err.Error()), 80, "short enough for the narrow status cell")
	assert.Equal(t, "review", st.tasks[tk.ID].Status)

	// Answered: it closes.
	now := time.Now()
	st.tasks[tk.ID].Questions[0].AnsweredAt = &now
	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	assert.Equal(t, "done", got.Status)
}

// The system's split offer never holds a task back; closing the task closes
// the offer as moot, and not as a decision of the owner.
func TestUpdate_Done_SplitProposalDoesNotBlockAndBecomesMoot(t *testing.T) {
	tk := qaTask("HERO-2", "review", splitQ("Q1"))
	svc, st, _ := newQAService(t, tk)

	done := "done"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	q := st.tasks[tk.ID].Questions[0]
	require.False(t, q.Open())
	assert.Equal(t, taskmodel.AnswerMoot, q.AnsweredWith)
}

// A parent whose last subtask is done stays open while the owner has a
// question on it, and a comment lists the question.
func TestAutoComplete_ParentWaitsForOpenQuestions(t *testing.T) {
	parent := qaTask("HERO-3", "in_progress", ownerQ("Q6", "Switch it on in prod?"), splitQ("Q7"))
	svc, st, notes := newQAService(t, parent)

	require.NoError(t, svc.checkParentAutoComplete(testCtx(), parent.ID))
	assert.Equal(t, "in_progress", st.tasks[parent.ID].Status, "the parent stays open")
	require.Len(t, notes.bodies, 1)
	assert.Contains(t, notes.bodies[0], "Q6")
	assert.NotContains(t, notes.bodies[0], "Q7", "the split offer is not an open question for the owner")
	assert.True(t, st.tasks[parent.ID].Questions[1].Open(), "nothing was closed")

	// Once Q6 is answered the parent completes and the split offer becomes moot.
	now := time.Now()
	st.tasks[parent.ID].Questions[0].AnsweredAt = &now
	require.NoError(t, svc.checkParentAutoComplete(testCtx(), parent.ID))
	assert.Equal(t, "done", st.tasks[parent.ID].Status)
	assert.Equal(t, taskmodel.AnswerMoot, st.tasks[parent.ID].Questions[1].AnsweredWith)
}

// A task that gets a subtask no longer needs the offer to split it.
func TestMootParentSplit_ClosesTheOfferWhenASubtaskIsAdded(t *testing.T) {
	parent := qaTask("HERO-4", "todo", ownerQ("Q1", "Which approach?"), splitQ("Q2"))
	svc, st, _ := newQAService(t, parent)

	svc.mootParentSplit(testCtx(), &parent.ID)

	qs := st.tasks[parent.ID].Questions
	assert.True(t, qs[0].Open(), "the owner's own question stays open")
	assert.Equal(t, taskmodel.AnswerMoot, qs[1].AnsweredWith)
	svc.mootParentSplit(testCtx(), nil) // a task without a parent is a no-op
}

// The owner's direct close asks for an explanation, but a task that cannot be
// closed yet is refused first, so nobody types a reason for nothing.
func TestCloseDirect_OpenQuestionRefusedBeforeTheExplanation(t *testing.T) {
	tk := qaTask("HERO-5", "in_progress", ownerQ("Q1", "Which way?"))
	svc, _, _ := newQAService(t, tk)
	empty := ""
	_, err := svc.closeDirect(testCtx(), tk.ID.Hex(), &task.UpdateInput{Reason: &empty, CloseDirect: true})
	requireValidation(t, err)
	assert.Contains(t, err.Error(), "Q1")
}

// If the moot write is lost when the task is closed, the next read and the
// next update of the closed task close the offer, and in between it never
// blocked anything.
func TestMootClose_LostWriteHealsOnReadAndUpdate(t *testing.T) {
	tk := qaTask("HERO-6", "review", splitQ("Q1"))
	svc, st, _ := newQAService(t, tk)
	st.failAnswers = 1

	done := "done"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err, "a lost moot write does not fail the close")
	require.True(t, st.tasks[tk.ID].Questions[0].Open(), "the first write failed")

	got, err := svc.GetByID(testCtx(), tk.ID.Hex())
	require.NoError(t, err)
	assert.False(t, got.Questions[0].Open(), "the read closes it and shows it closed")
	assert.Equal(t, taskmodel.AnswerMoot, st.tasks[tk.ID].Questions[0].AnsweredWith)

	// Same through a later update of the closed task.
	tk2 := qaTask("HERO-7", "done", splitQ("Q1"))
	svc2, st2, _ := newQAService(t, tk2)
	title := "renamed"
	_, err = svc2.Update(testCtx(), tk2.ID.Hex(), &task.UpdateInput{Title: &title})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.AnswerMoot, st2.tasks[tk2.ID].Questions[0].AnsweredWith)
}

// An open parent with subtasks whose moot write was lost is healed on the next
// read; a task without subtasks keeps its offer.
func TestMootClose_OpenParentWithSubtasksHeals(t *testing.T) {
	parent := qaTask("HERO-8", "todo", splitQ("Q1"))
	svc, st, _ := newQAService(t, parent)
	subs := 0
	st.countSubtasksFn = func(context.Context, []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
		return map[string]taskmodel.SubtaskCount{parent.ID.Hex(): {Total: subs}}, nil
	}

	got, err := svc.GetByID(testCtx(), parent.ID.Hex())
	require.NoError(t, err)
	assert.True(t, got.Questions[0].Open(), "no subtasks: the offer stays")

	// A subtask is added but the moot write fails.
	subs = 1
	st.failAnswers = 1
	svc.mootParentSplit(testCtx(), &parent.ID)
	require.True(t, st.tasks[parent.ID].Questions[0].Open())

	got, err = svc.GetByID(testCtx(), parent.ID.Hex())
	require.NoError(t, err)
	assert.False(t, got.Questions[0].Open())
	assert.Equal(t, taskmodel.AnswerMoot, st.tasks[parent.ID].Questions[0].AnsweredWith)
}
