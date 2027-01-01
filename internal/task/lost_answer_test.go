package task_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// slowStore makes the first write and answers it with an error after wait. A
// database that is down (dead) makes nothing and lets every call wait for the end
// of its time.
type slowStore struct {
	wait   time.Duration
	dead   bool
	hangs  bool // the writes after the first wait in vain, the reads work
	stored *model.Task
	writes int
}

func (s *slowStore) write(ctx context.Context, t *model.Task) error {
	s.writes++
	if s.writes == 1 {
		if !s.dead {
			made := *t
			s.stored = &made
		}
		time.Sleep(s.wait)
		return context.DeadlineExceeded
	}
	if s.dead || s.hangs {
		<-ctx.Done()
		return ctx.Err()
	}
	return task.ErrTaskChanged // the first write moved the counter, or took the key
}

func (s *slowStore) Update(ctx context.Context, t *model.Task) error { return s.write(ctx, t) }
func (s *slowStore) Create(ctx context.Context, t *model.Task) error { return s.write(ctx, t) }

func (s *slowStore) FindByID(ctx context.Context, _ bson.ObjectID) (*model.Task, error) {
	if s.dead {
		<-ctx.Done()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return s.stored, nil
}

// TestLostAnswer_Slow: the time for finding out what became of a write starts
// when its answer is lost, however long the write itself took.
func TestLostAnswer_Slow(t *testing.T) {
	for name, store := range map[string]func(context.Context, *slowStore) error{
		"a save": func(ctx context.Context, s *slowStore) error {
			rev := int64(1)
			return task.StoreGuarded(ctx, s, &model.Task{ID: bson.NewObjectID(), PendingRev: &rev})
		},
		"a new task": func(ctx context.Context, s *slowStore) error {
			return task.StoreNew(ctx, s, &model.Task{})
		},
	} {
		for _, wait := range []time.Duration{0, 3100 * time.Millisecond, time.Minute} {
			t.Run(name+" lost after "+wait.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					require.NoError(t, store(t.Context(), &slowStore{wait: wait}))
				})
			})
		}
		t.Run(name+", the second write hangs", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				require.NoError(t, store(t.Context(), &slowStore{wait: time.Minute, hangs: true}))
			})
		})
		t.Run(name+", the database is down", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, start := &slowStore{wait: time.Minute, dead: true}, time.Now()
				require.ErrorIs(t, store(t.Context(), s), context.DeadlineExceeded)
				require.Greater(t, s.writes, 1, "it was tried again")
				require.LessOrEqual(t, time.Since(start)-s.wait, 8*time.Second, "the tries end")
			})
		})
	}
}
