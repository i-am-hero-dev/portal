package questiontriage

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/questiontriage/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	svcmocks "iamhero.dev/internal/task/service/mocks"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// taskBook is a mock of the task storage that keeps tasks and their questions. Its
// conditions are those of the storage, which has its own tests on MongoDB.
type taskBook struct {
	*taskmocks.Storage
	*svcmocks.QuestionStore
	t    *testing.T
	rows map[bson.ObjectID]*taskmodel.Task
}

func newTaskBook(t *testing.T) *taskBook {
	t.Helper()
	b := &taskBook{Storage: taskmocks.NewStorage(t), QuestionStore: svcmocks.NewQuestionStore(t), t: t, rows: map[bson.ObjectID]*taskmodel.Task{}}
	b.Storage.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
		if row := b.row(ctx, id); row != nil {
			return b.copied(row), nil
		}
		return nil, task.ErrTaskNotFound
	}).Maybe()
	q := b.QuestionStore.EXPECT()
	q.AddQuestions(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, id bson.ObjectID, prev int, qs []taskmodel.Question, seq int, w *taskmodel.ScenarioWrite) error {
			assert.Nil(t, w, "no scenario is written")
			row := b.row(ctx, id)
			if row == nil || row.QuestionSeq != prev {
				return errx.Conflict("the task's questions changed meanwhile")
			}
			row.Questions, row.QuestionSeq = append(row.Questions, b.copied(&taskmodel.Task{Questions: qs}).Questions...), seq
			return nil
		}).Maybe()
	q.SettleQuestionTriage(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, id bson.ObjectID, qid string, to *taskmodel.QuestionTriage) (bool, error) {
			if row := b.row(ctx, id); row != nil {
				if found := row.Question(qid); found != nil && found.InTriage() {
					kept := *to
					found.Triage = &kept
					return true, nil
				}
			}
			return false, nil
		}).Maybe()
	q.ListWithOpenQuestions(mock.Anything).RunAndReturn(func(ctx context.Context) (out []*taskmodel.Task, _ error) {
		for id := range b.rows {
			if row := b.row(ctx, id); row != nil && row.OpenQuestions() > 0 {
				out = append(out, b.copied(row))
			}
		}
		slices.SortFunc(out, func(x, y *taskmodel.Task) int {
			return cmp.Or(y.UpdatedAt.Compare(x.UpdatedAt), bytes.Compare(y.ID[:], x.ID[:]))
		})
		return out, nil
	}).Maybe()
	q.CountOpenQuestions(mock.Anything).RunAndReturn(func(ctx context.Context) (n int, _ error) {
		for id := range b.rows {
			if row := b.row(ctx, id); row != nil {
				n += row.OpenQuestions()
			}
		}
		return n, nil
	}).Maybe()
	return b
}

// row is the task as the tenant of the context sees it.
func (b *taskBook) row(ctx context.Context, id bson.ObjectID) *taskmodel.Task {
	if row := b.rows[id]; row != nil && row.TenantID == tenant.MustGet(ctx) {
		return row
	}
	return nil
}

// copied is the task as it comes back from the database.
func (b *taskBook) copied(row *taskmodel.Task) *taskmodel.Task {
	b.t.Helper()
	raw, err := bson.Marshal(row)
	assert.NoError(b.t, err)
	out := &taskmodel.Task{}
	assert.NoError(b.t, bson.Unmarshal(raw, out))
	return out
}

// stale is a mock of the store the sweep reads: questions asked before the cutoff that are
// still being sorted, of every tenant.
func (b *taskBook) stale() *mocks.StaleStore {
	b.t.Helper()
	s := mocks.NewStaleStore(b.t)
	s.EXPECT().StaleTriages(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, before time.Time) (out []taskstore.StaleTriage, _ error) {
		for id, row := range b.rows {
			for i := range row.Questions {
				if q := &row.Questions[i]; q.InTriage() && q.AskedAt.Before(before) {
					out = append(out, taskstore.StaleTriage{TenantID: row.TenantID, TaskID: id, QuestionID: q.ID})
				}
			}
		}
		return out, nil
	})
	return s
}

// ledger is a mock of the budget that keeps what was reserved and returned.
type ledger struct {
	*mocks.Budget
	limit int64
	days  map[string]int64
}

func newLedger(t *testing.T) *ledger {
	t.Helper()
	l := &ledger{Budget: mocks.NewBudget(t), limit: DailyLimitMicros, days: map[string]int64{}}
	l.EXPECT().Reserve(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, day time.Time, micros int64) (bool, error) {
		assert.Positive(t, micros)
		if l.days[dayID(day)]+micros > l.limit {
			return false, nil
		}
		l.days[dayID(day)] += micros
		return true, nil
	}).Maybe()
	l.EXPECT().Return(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, day time.Time, micros int64) error {
		l.days[dayID(day)] -= micros
		return nil
	}).Maybe()
	return l
}

func (l *ledger) spent() (sum int64) {
	for _, micros := range l.days {
		sum += micros
	}
	return sum
}
