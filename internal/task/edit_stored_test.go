package task_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// busyStore refuses the first losses writes as if somebody was faster.
type busyStore struct {
	losses, reads, writes int
	fail                  error
}

func (s *busyStore) FindByID(_ context.Context, id bson.ObjectID) (*model.Task, error) {
	s.reads++
	return &model.Task{ID: id, Rev: int64(s.reads)}, nil
}

func (s *busyStore) Update(_ context.Context, t *model.Task) error {
	s.writes++
	if s.fail != nil {
		return s.fail
	}
	if t.PendingRev == nil || *t.PendingRev != int64(s.reads) {
		return errors.New("not guarded by the counter it was read with")
	}
	if s.writes <= s.losses {
		return task.ErrTaskChanged
	}
	return nil
}

func TestEditStored(t *testing.T) {
	broken := errors.New("no database")
	cases := []struct {
		name    string
		store   busyStore
		write   bool
		editErr error
		written bool
		err     error
		writes  int
	}{
		{"first try", busyStore{}, true, nil, true, nil, 1},
		{"after lost races", busyStore{losses: task.WriteTries - 1}, true, nil, true, nil, task.WriteTries},
		{"gives up", busyStore{losses: 100}, true, nil, false, task.ErrTaskChanged, task.WriteTries},
		{"no database", busyStore{fail: broken}, true, nil, false, broken, 4},
		{"a refusal is not tried again", busyStore{fail: errx.Validation("no")}, true, nil, false, errx.Validation("no"), 1},
		{"nothing to write", busyStore{}, false, nil, false, nil, 0},
		{"edit refuses", busyStore{}, true, broken, false, broken, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, written, err := task.EditStored(context.Background(), &tc.store, bson.NewObjectID(), func(*model.Task) (bool, error) {
				return tc.write, tc.editErr
			})
			require.ErrorIs(t, err, tc.err)
			require.Equal(t, tc.written, written)
			require.Equal(t, tc.writes, tc.store.writes)
		})
	}
}

// quickStore loses the answers of a new task and says whether it was stored.
type quickStore struct {
	stored  bool
	refuse  error // the answer to a second try
	creates int
	ids     map[bson.ObjectID]bool
}

func (s *quickStore) FindByID(_ context.Context, id bson.ObjectID) (*model.Task, error) {
	if !s.stored {
		return nil, task.ErrTaskNotFound
	}
	return &model.Task{ID: id}, nil
}

func (s *quickStore) Create(_ context.Context, t *model.Task) error {
	s.creates++
	s.ids[t.ID] = true
	if s.creates > 1 && s.refuse != nil {
		return s.refuse
	}
	return errors.New("no answer")
}

func TestStoreNew(t *testing.T) {
	taken := errx.Conflict("the key is taken")
	for name, tc := range map[string]struct {
		store   quickStore
		err     string
		creates int
	}{
		"stored, the second try is refused by the first": {quickStore{stored: true, refuse: taken}, "", 2},
		"not stored, the key was taken meanwhile":        {quickStore{refuse: taken}, taken.Error(), 2},
		"no try gets an answer":                          {quickStore{}, "no answer", 4},
	} {
		t.Run(name, func(t *testing.T) {
			tc.store.ids = map[bson.ObjectID]bool{}
			err := task.StoreNew(context.Background(), &tc.store, &model.Task{})
			if tc.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.err)
			}
			require.Equal(t, tc.creates, tc.store.creates)
			require.Len(t, tc.store.ids, 1, "one id for every try")
		})
	}
	t.Run("a request that is over sends nothing", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		store := &quickStore{ids: map[bson.ObjectID]bool{}}
		require.ErrorIs(t, task.StoreNew(ctx, store, &model.Task{}), context.Canceled)
		require.Zero(t, store.creates)
	})
}
