//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/filing/mocks"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// S4: two workers file one round at the same moment.
func TestFile_TwoWorkersAtOnce(t *testing.T) {
	r := newFilerRig(t)
	defect, idea := found(model.KindDefect, "empty-list"), found(model.KindBeyond, "export")
	rd := r.round(model.StateFound, defect, found(model.KindGap, "who-edits"), idea)
	store := r.filer.Tasks
	tasks := mocks.NewTasks(t) // passes to the real stores
	r.filer.Tasks = tasks
	tasks.EXPECT().FindByFinding(mock.Anything, mock.Anything).RunAndReturn(store.FindByFinding)
	tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).RunAndReturn(store.FindByIDWithDeleted)
	tasks.EXPECT().AddGapQuestion(mock.Anything, r.epic.ID, mock.Anything, mock.Anything).RunAndReturn(store.AddGapQuestion)
	both := meet(t)
	tasks.EXPECT().Create(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, in *task.CreateInput) (*taskmodel.Task, error) {
			both.wait() // neither writes before both found nothing
			return store.Create(ctx, in)
		})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 3 {
				if _, err := r.file(rd.ID); err == nil {
					return
				}
			}
		})
	}
	wg.Wait()
	require.GreaterOrEqual(t, both.arrived(), 2, "both workers came to write")
	defects := r.defects()
	require.Len(t, defects, 1)
	assert.Equal(t, taskmodel.StatusTodo, defects[0].Status)
	assert.Equal(t, taskmodel.TypeBug, defects[0].Type)
	assert.Len(t, r.epicNow().Questions, 1)
	wish, err := r.tasks.FindByFinding(r.ctx, idea.Key)
	require.NoError(t, err, "one task for the idea: the index allows no second")
	assert.Equal(t, taskmodel.StatusSomeday, wish.Status)
	assert.Nil(t, wish.ParentTaskID)
	require.Len(t, wish.Links, 1)
	assert.Equal(t, "https://hub.example/t/DEMO-1", wish.Links[0].URL)
	got := r.stored(rd.ID)
	assert.Equal(t, model.StateFound, got.State, "filing never changes the round")
	require.Len(t, got.Filings, 3)
	for _, f := range got.Filings {
		assert.Equal(t, model.FilingFiled, f.State, f.Key)
	}
}

// S13: two gaps for the last place, at the same moment.
func TestFile_TwoGapsForTheLastPlace(t *testing.T) {
	r := newFilerRig(t)
	r.fill(taskmodel.MaxQuestions - 1)
	before, open := r.epicNow(), r.openCount()
	a, b := found(model.KindGap, "who-edits"), found(model.KindGap, "who-deletes")
	ra, rb := r.round(model.StateFound, a), r.round(model.StateFound, b)
	store := r.filer.Tasks
	tasks := mocks.NewTasks(t) // passes to the real stores
	r.filer.Tasks = tasks
	tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).RunAndReturn(store.FindByIDWithDeleted)
	both := meet(t)
	tasks.EXPECT().AddGapQuestion(mock.Anything, r.epic.ID, before.QuestionSeq, mock.Anything).
		RunAndReturn(func(ctx context.Context, id bson.ObjectID, prev int, q *taskmodel.Question) (bool, error) {
			both.wait() // both read 29 questions before either writes
			return store.AddGapQuestion(ctx, id, prev, q)
		}).Times(2)
	var wg sync.WaitGroup
	for _, rd := range []*model.Round{ra, rb} {
		wg.Go(func() {
			_, err := r.file(rd.ID)
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	after := r.epicNow()
	assert.Len(t, after.Questions, taskmodel.MaxQuestions)
	assert.Equal(t, before.QuestionSeq+1, after.QuestionSeq)
	assert.Equal(t, before.Rev+3, after.Rev, "the question and the mark of each round")
	assert.Equal(t, open+1, r.openCount(), "the count of open questions moved once")
	got := []string{states(r.stored(ra.ID))[a.Key], states(r.stored(rb.ID))[b.Key]}
	assert.ElementsMatch(t, []string{model.FilingFiled, model.FilingCancelled}, got)
	for _, rec := range []model.Filing{r.stored(ra.ID).Filings[0], r.stored(rb.ID).Filings[0]} {
		if rec.State == model.FilingCancelled {
			assert.Equal(t, filing.ReasonQuestionsFull, rec.Reason)
		}
	}
}

// openCount is the stored count of the epic's open questions.
func (r *filerRig) openCount() int {
	r.t.Helper()
	var doc struct {
		N int `bson:"openQuestions"`
	}
	require.NoError(r.t, r.ses.Collection("tasks").FindOne(r.ctx, bson.D{{Key: "_id", Value: r.epic.ID}}).Decode(&doc))
	return doc.N
}

// S14: somebody asks a question between the worker's read of the epic and its write.
func TestFile_AnotherAskerIsNotTheSameKey(t *testing.T) {
	r := newFilerRig(t)
	r.fill(5)
	gap := found(model.KindGap, "who-edits")
	rd := r.round(model.StateFound, gap)
	store := r.filer.Tasks
	tasks := mocks.NewTasks(t) // passes to the real stores, with a question in between
	r.filer.Tasks = tasks
	tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).RunAndReturn(store.FindByIDWithDeleted)
	stale := tasks.EXPECT().AddGapQuestion(mock.Anything, r.epic.ID, 5, mock.Anything).
		RunAndReturn(func(ctx context.Context, id bson.ObjectID, prev int, q *taskmodel.Question) (bool, error) {
			r.ask(6, "asked-by-somebody")
			ok, err := store.AddGapQuestion(ctx, id, prev, q)
			assert.False(t, ok, "the sequence it read is stale")
			return ok, err
		}).Once()
	tasks.EXPECT().AddGapQuestion(mock.Anything, r.epic.ID, 6, mock.Anything).
		RunAndReturn(store.AddGapQuestion).Once().NotBefore(stale)

	_, err := r.file(rd.ID)
	require.NoError(t, err)
	q := r.epicNow().Questions
	require.Len(t, q, 7)
	assert.Equal(t, "Q6", q[5].ID)
	assert.Equal(t, "Q7", q[6].ID)
	assert.Equal(t, gap.Key, q[6].Gap)
	assert.Equal(t, model.FilingFiled, states(r.stored(rd.ID))[gap.Key])
}

// S13 in one order: question 30 is asked between the worker's read of the epic and its
// write.
func TestFile_SomebodyTakesTheLastPlace(t *testing.T) {
	r := newFilerRig(t)
	r.fill(taskmodel.MaxQuestions - 1)
	gap := found(model.KindGap, "who-edits")
	rd := r.round(model.StateFound, gap)
	store := r.filer.Tasks
	tasks := mocks.NewTasks(t) // passes to the real stores, with a question in between
	r.filer.Tasks = tasks
	tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).RunAndReturn(store.FindByIDWithDeleted)
	tasks.EXPECT().AddGapQuestion(mock.Anything, r.epic.ID, taskmodel.MaxQuestions-1, mock.Anything).
		RunAndReturn(func(ctx context.Context, id bson.ObjectID, prev int, q *taskmodel.Question) (bool, error) {
			r.ask(taskmodel.MaxQuestions, "asked-by-somebody")
			return store.AddGapQuestion(ctx, id, prev, q)
		}).Once()

	_, err := r.file(rd.ID)
	require.NoError(t, err)
	assert.Len(t, r.epicNow().Questions, taskmodel.MaxQuestions)
	rec := r.stored(rd.ID).Filings[0]
	assert.Equal(t, model.FilingCancelled, rec.State)
	assert.Equal(t, filing.ReasonQuestionsFull, rec.Reason)
}
