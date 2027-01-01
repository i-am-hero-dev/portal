package service

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// unneededRig is a task with two access questions. Nothing but the store and the event is
// expected: a scenario, a message or a publication would fail the test.
type unneededRig struct {
	svc    *TaskService
	st     *mocks.UnneededCloser
	pub    *eventmocks.Publisher
	before *model.Task
}

func newUnneededRig(t *testing.T, after *model.Task) *unneededRig {
	t.Helper()
	asked := utc.Now().Add(-time.Hour)
	access := func(id string) model.Question {
		return model.Question{ID: id, Text: "May I?", OwnerHands: "the yes", Kind: model.KindAccess, AskedAt: asked, SessionID: "s-1", Replaces: "Q0", Positions: []model.Position{{CommentID: "old"}}}
	}
	r := &unneededRig{st: mocks.NewUnneededCloser(t), pub: eventmocks.NewPublisher(t)}
	r.before = &model.Task{ID: bson.NewObjectID(), TenantID: "tenant-1", Key: "DEMO-1", Status: model.StatusHold, Questions: []model.Question{
		{ID: "Q0", Text: "Who?", Answer: "Alice.", AnsweredWith: model.AnswerOwn, AnsweredAt: &asked}, access("Q1"), access("Q2"),
	}}
	st := mocks.NewStorage(t)
	st.EXPECT().FindByID(mock.Anything, r.before.ID).Return(r.before, nil).Once()
	if after != nil {
		st.EXPECT().FindByID(mock.Anything, r.before.ID).Return(after, nil).Once()
		r.pub.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(e *eventmodel.Event) bool { return e.EventType == "task.updated" })).Return(nil).Once()
	}
	r.svc = &TaskService{storage: struct {
		*mocks.Storage
		*mocks.UnneededCloser
	}{st, r.st}, publisher: r.pub, watcher: mocks.NewWatcher(t), libraries: mocks.NewPublisher(t), log: zap.NewNop()}
	return r
}

func (r *unneededRig) close(ids ...string) (*model.Task, error) {
	in := make([]task.QuestionSettled, len(ids))
	for i, id := range ids {
		in[i] = task.QuestionSettled{QuestionID: id, Answer: " PR #12 is merged. ", Positions: []model.Position{{CommentID: "a", Model: "Claude"}, {CommentID: "b", Model: "Codex"}}}
	}
	return r.svc.CloseUnneeded(agentCtx(), r.before.ID.Hex(), in)
}

func (r *unneededRig) stores(id string, err error) {
	r.st.EXPECT().CloseUnneeded(mock.Anything, r.before.ID, id, mock.MatchedBy(func(a *model.SettledAnswer) bool {
		return a.Answer == "PR #12 is merged." && a.By != "" && len(a.Positions) == 3 && a.Positions[2].CommentID == "b"
	}), mock.Anything).Return(err).Once()
}

func TestCloseUnneeded_DecidesNothing(t *testing.T) {
	after := &model.Task{Key: "DEMO-1"}
	r := newUnneededRig(t, after)
	r.stores("Q1", nil)
	got, err := r.close("Q1")
	require.NoError(t, err)
	assert.Same(t, after, got)

	q := r.before.Question("Q1")
	now := utc.Now()
	q.Answer, q.AnsweredWith, q.AnsweredAt, q.RecordedBy = "PR #12 is merged.", model.AnswerMoot, &now, "agent"
	assert.Empty(t, r.before.ReplacedBy(r.before.Question("Q0")), "what the owner decided still stands")
	assert.Nil(t, r.before.OwnersStep())
	assert.False(t, q.OwnerDecided())
	none := func(bson.ObjectID) string { return "" }
	assert.Len(t, r.before.HeldReasons(none, now), 1, "Q2 still holds the task")
	r.before.Questions = r.before.Questions[:2]
	assert.Empty(t, r.before.HeldReasons(none, now), "the last one is closed")
	assert.Empty(t, r.before.BlockingQuestions())
}

func TestCloseUnneeded_TheFirstIsKept(t *testing.T) {
	r := newUnneededRig(t, &model.Task{Key: "DEMO-1"})
	r.stores("Q1", nil)
	r.stores("Q2", errx.Conflict("answered meanwhile"))
	_, err := r.close("Q1", "Q2")
	require.ErrorContains(t, err, "1 of 2 questions are closed, up to Q1")
	assert.Equal(t, errx.KindConflict, kindOf(t, err))
}

func TestCloseUnneeded_ALostAnswerIsTold(t *testing.T) {
	r := newUnneededRig(t, &model.Task{Key: "DEMO-1"})
	r.stores("Q1", errors.New("connection reset"))
	_, err := r.close("Q1")
	require.ErrorContains(t, err, "connection reset")
}

func TestCloseUnneeded_AConflictTellsNobody(t *testing.T) {
	r := newUnneededRig(t, nil)
	r.stores("Q1", errx.Conflict("answered meanwhile"))
	_, err := r.close("Q1")
	assert.Equal(t, errx.KindConflict, kindOf(t, err))
}

func TestCloseUnneeded_AllAreCheckedFirst(t *testing.T) {
	r := newUnneededRig(t, nil)
	r.before.Questions[2].Kind = model.KindSecret
	_, err := r.close("Q1", "Q2")
	assert.Equal(t, errx.KindForbidden, kindOf(t, err))

	r = newUnneededRig(t, nil)
	r.before.Status = model.StatusCancelled
	_, err = r.close("Q1")
	assert.Equal(t, errx.KindConflict, kindOf(t, err))
}
