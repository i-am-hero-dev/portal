//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/repair/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

const (
	alice = "alice"
	shop  = "acme/shop"
)

var noon = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// lanes is the storage on a database of this test.
func lanes(t *testing.T) *storage.Storage {
	t.Helper()
	s := storage.New(dockermongo.OwnDatabase(t))
	require.NoError(t, s.EnsureIndexes(t.Context()))
	return s
}

// look is a new look at pull request 7 of acme/shop, with a run id of its own.
func look(head string, at time.Time) *model.Lane {
	return &model.Lane{
		TenantID: alice, Repo: shop, PR: 7, Day: model.DayOf(at), RunID: bson.NewObjectID(), TaskID: bson.NewObjectID(),
		TaskKey: "DEMO-1", ProjectID: bson.NewObjectID(), Head: head, At: at, Deadline: at.Add(model.Timeout),
	}
}

// yes and no say what a conditional write must answer.
func yes(t *testing.T, ok bool, err error) {
	t.Helper()
	require.NoError(t, err)
	require.True(t, ok)
}

func no(t *testing.T, ok bool, err error) {
	t.Helper()
	require.NoError(t, err)
	require.False(t, ok)
}

// stored is the lane of pull request 7 as it is in the database.
func stored(t *testing.T, s *storage.Storage) *model.Lane {
	t.Helper()
	l, err := s.Get(t.Context(), alice, shop, 7)
	require.NoError(t, err)
	return l
}

func reserved(t *testing.T, s *storage.Storage, l *model.Lane) *model.Lane {
	t.Helper()
	ok, err := s.Reserve(t.Context(), l)
	yes(t, ok, err)
	return l
}

func moved(t *testing.T, s *storage.Storage, l *model.Lane, from, to string) {
	t.Helper()
	ok, err := s.Move(t.Context(), l, []string{from}, to)
	yes(t, ok, err)
}

// ending is a lane whose run is over: its hand-over is to do.
func ending(t *testing.T, s *storage.Storage, l *model.Lane) *model.Lane {
	t.Helper()
	reserved(t, s, l)
	moved(t, s, l, model.Reserved, model.Ending)
	return l
}

// finished is a lane whose run was handed over, with next the head still to judge.
func finished(t *testing.T, s *storage.Storage, l *model.Lane, next string) *model.Lane {
	t.Helper()
	ending(t, s, l)
	ok, err := s.TakeHandoff(t.Context(), l, l.At, l.At.Add(time.Minute))
	yes(t, ok, err)
	ok, err = s.Finish(t.Context(), l, next)
	yes(t, ok, err)
	return l
}

// atOnce runs write for both snapshots at the same moment and returns the one that won.
func atOnce(t *testing.T, a, b *model.Lane, write func(context.Context, *model.Lane) (bool, error)) *model.Lane {
	t.Helper()
	both, won, errs := []*model.Lane{a, b}, make([]bool, 2), make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range both {
		wg.Go(func() {
			<-start
			won[i], errs[i] = write(t.Context(), both[i])
		})
	}
	close(start)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.NotEqual(t, won[0], won[1], "exactly one wins")
	if won[0] {
		return a
	}
	return b
}
