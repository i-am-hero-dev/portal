//go:build integration

package storage_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// The earlier file stays, with its bytes, until the new one is stored.
func TestReplace_FailedStoreKeepsTheEarlierFile(t *testing.T) {
	store, objects := newDirectStore(t)
	s, ctx, task := newSvc(t).WithBlobs(store), ctxFor("t1"), bson.NewObjectID()
	first, err := s.Replace(ctx, task, "review.md", []byte("first"))
	require.NoError(t, err)

	objects.down = true
	_, err = s.Replace(ctx, task, "review.md", []byte("second"))
	require.ErrorContains(t, err, "store is down")
	list, err := s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, first.ID, list[0].ID)
	require.Equal(t, []byte("first"), objects.data[first.Key])

	objects.down = false
	second, err := s.Replace(ctx, task, "review.md", []byte("second"))
	require.NoError(t, err)
	list, err = s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, second.ID, list[0].ID)
	require.Len(t, objects.data, 1, "the bytes of the replaced file are gone")
}

// Of uploads of one name at once exactly one stays.
func TestReplace_AtOnceKeepsTheLatest(t *testing.T) {
	s, ctx, task := newSvc(t), ctxFor("t1"), bson.NewObjectID()
	for range 20 {
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				_, err := s.Replace(ctx, task, "review.md", []byte("text"))
				require.NoError(t, err)
			})
		}
		wg.Wait()
		list, err := s.List(ctx, task)
		require.NoError(t, err)
		require.Len(t, list, 1)
	}
}

// An upload that began first and is stored last leaves the later one in place.
func TestReplace_StoredInReverseKeepsTheLater(t *testing.T) {
	store, objects := newDirectStore(t)
	entered, release := make(chan struct{}), make(chan struct{})
	objects.beforePut = func(data []byte) { // holds the Put of the bytes "slow" until released
		if string(data) == "slow" {
			close(entered)
			<-release
		}
	}
	s, ctx, task := newSvc(t).WithBlobs(store), ctxFor("t1"), bson.NewObjectID()
	done := make(chan error, 1)
	go func() {
		_, err := s.Replace(ctx, task, "review.md", []byte("slow"))
		done <- err
	}()
	<-entered
	time.Sleep(2 * time.Millisecond) // MongoDB keeps milliseconds
	later, err := s.Replace(ctx, task, "review.md", []byte("later"))
	require.NoError(t, err)
	close(release)
	require.NoError(t, <-done)

	list, err := s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, later.ID, list[0].ID)
	require.Len(t, objects.data, 1, "the bytes of the earlier one are gone")
}
