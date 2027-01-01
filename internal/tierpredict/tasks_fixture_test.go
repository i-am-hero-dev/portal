package tierpredict_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tierpredict/mocks"
	"iamhero.dev/pkg/utc"
)

// taskState is what the Tasks mock remembers; the Tiers mock writes on the same tasks.
type taskState struct {
	mu   sync.Mutex
	byID map[string]*taskmodel.Task
	// onGet runs when a task is read, to model a change while the model is thinking.
	onGet func(id string)
}

func newTasks(t *testing.T, ts ...*taskmodel.Task) (*mocks.Tasks, *taskState) {
	t.Helper()
	m, s := mocks.NewTasks(t), &taskState{byID: map[string]*taskmodel.Task{}}
	for _, tk := range ts {
		s.byID[tk.ID.Hex()] = tk
	}
	m.EXPECT().GetByID(mock.Anything, mock.Anything).RunAndReturn(s.get).Maybe()
	m.EXPECT().CloseSplitOffers(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.closeSplitOffers).Maybe()
	return m, s
}

// copyTask: the caller reads it without the lock, while the Tiers mock writes.
func copyTask(t *taskmodel.Task) *taskmodel.Task {
	c := *t
	if t.Tier != nil {
		tier := *t.Tier
		c.Tier = &tier
	}
	c.Questions = slices.Clone(t.Questions)
	return &c
}

func (s *taskState) get(_ context.Context, id string) (*taskmodel.Task, error) {
	if s.onGet != nil {
		s.onGet(id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.byID[id]
	if !ok {
		return nil, task.ErrTaskNotFound
	}
	return copyTask(t), nil
}

func (s *taskState) closeSplitOffers(_ context.Context, id, why string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.byID[id]
	for i := range t.Questions {
		if q := &t.Questions[i]; q.Open() && q.IsSplitProposal() {
			now := utc.Now()
			q.Answer, q.AnsweredWith, q.AnsweredAt = "Moot: "+why+".", taskmodel.AnswerMoot, &now
		}
	}
	return nil
}

// newUnpredicted lists fixed tasks, in id order.
func newUnpredicted(t *testing.T, tasks []*taskmodel.Task) *mocks.Unpredicted {
	t.Helper()
	m := mocks.NewUnpredicted(t)
	m.EXPECT().ListWithoutTier(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, after bson.ObjectID, _ time.Time, limit int) ([]*taskmodel.Task, error) {
			var out []*taskmodel.Task
			for _, tk := range tasks {
				if tk.ID.Hex() > after.Hex() && len(out) < limit {
					out = append(out, copyTask(tk))
				}
			}
			return out, nil
		}).Maybe()
	return m
}
