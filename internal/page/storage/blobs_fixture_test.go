//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/page"
	"iamhero.dev/internal/page/mocks"
)

// newSpy passes every call to real and counts the objects that exist there.
func newSpy(t *testing.T, real page.Blobs) (*mocks.Blobs, func() int) {
	t.Helper()
	var mu sync.Mutex
	keys := map[string]bool{}
	set := func(key string, exists bool) {
		mu.Lock()
		defer mu.Unlock()
		if exists {
			keys[key] = true
		} else {
			delete(keys, key)
		}
	}
	spy := mocks.NewBlobs(t)
	spy.EXPECT().Put(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, key string, data []byte) error {
			set(key, true)
			return real.Put(ctx, key, data)
		}).Maybe()
	spy.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(real.Get).Maybe()
	spy.EXPECT().Delete(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, key string) error {
		set(key, false)
		return real.Delete(ctx, key)
	}).Maybe()
	return spy, func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(keys)
	}
}

// stageStore is an R2 store that takes direct uploads, made of two generated mocks.
type stageStore struct {
	*mocks.R2Store
	*mocks.PageStageStore
}

// stagedObjects is what a stageStore holds and how often its bytes were written and read.
type stagedObjects struct {
	data  map[string][]byte
	puts  int
	reads int
}

func newStageStore(t *testing.T) (stageStore, *stagedObjects) {
	t.Helper()
	store := stageStore{R2Store: mocks.NewR2Store(t), PageStageStore: mocks.NewPageStageStore(t)}
	o := &stagedObjects{data: map[string][]byte{}}
	store.PageStageStore.EXPECT().UploadURL(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key string, _ int, _ time.Duration) (string, error) {
			return "https://objects.example/" + key, nil
		}).Maybe()
	store.PageStageStore.EXPECT().ObjectSize(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key string) (int64, error) { return int64(len(o.data[key])), nil }).Maybe()
	store.R2Store.EXPECT().Put(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key, _ string, data []byte) error {
			o.puts++
			o.data[key] = data
			return nil
		}).Maybe()
	store.R2Store.EXPECT().GetUpTo(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key string, _ int64) ([]byte, error) {
			o.reads++
			return o.data[key], nil
		}).Maybe()
	store.R2Store.EXPECT().Delete(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key string) error {
			delete(o.data, key)
			return nil
		}).Maybe()
	return store, o
}
