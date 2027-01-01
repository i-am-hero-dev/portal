//go:build integration

package storage_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/attachment/mocks"
	jobmocks "iamhero.dev/internal/objectjob/mocks"
)

// storedObjects is what a mocked store holds, how it was used and how it is made to fail.
type storedObjects struct {
	mu        sync.Mutex // guards Put
	data      map[string][]byte
	key       string // of the latest upload URL
	puts      int
	reads     int
	down      bool // every Put is refused
	beforePut func(data []byte)
}

// newBlobs is a store in memory.
func newBlobs(t *testing.T) (*mocks.Blobs, *storedObjects) {
	t.Helper()
	o := &storedObjects{data: map[string][]byte{}}
	b := mocks.NewBlobs(t)
	b.EXPECT().Put(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key, _ string, data []byte) error {
			if o.beforePut != nil {
				o.beforePut(data)
			}
			o.mu.Lock()
			defer o.mu.Unlock()
			if o.down {
				return errors.New("store is down")
			}
			o.puts++
			o.data[key] = data
			return nil
		}).Maybe()
	b.EXPECT().Delete(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, key string) error {
		delete(o.data, key)
		return nil
	}).Maybe()
	b.EXPECT().URL(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key, _ string, _ bool) (string, error) {
			return "https://r2.example/" + key, nil
		}).Maybe()
	b.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, key string) ([]byte, error) {
		o.reads++
		return o.data[key], nil
	}).Maybe()
	return b, o
}

// directStore is a store that takes direct uploads, made of two generated mocks.
type directStore struct {
	*mocks.Blobs
	*mocks.DirectBlobs
}

func newDirectStore(t *testing.T) (directStore, *storedObjects) {
	t.Helper()
	blobs, o := newBlobs(t)
	direct := mocks.NewDirectBlobs(t)
	direct.EXPECT().UploadURL(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key string, _ int, _ time.Duration) (string, error) {
			o.key = key
			return "https://r2.example/" + key, nil
		}).Maybe()
	direct.EXPECT().ObjectSize(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key string) (int64, error) { return int64(len(o.data[key])), nil }).Maybe()
	return directStore{Blobs: blobs, DirectBlobs: direct}, o
}

// startedJobs is the latest direct upload and whether its completion was signalled.
type startedJobs struct {
	in     attachment.DirectInput
	signal bool
}

func newDirectJobs(t *testing.T) (*jobmocks.StagedUploads, *startedJobs) {
	t.Helper()
	j := &startedJobs{}
	jobs := jobmocks.NewStagedUploads(t)
	jobs.EXPECT().Start(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, in attachment.DirectInput) error {
			j.in = in
			return nil
		}).Maybe()
	jobs.EXPECT().Complete(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, in attachment.DirectInput) error {
			j.signal = in.LinkID == j.in.LinkID
			return nil
		}).Maybe()
	return jobs, j
}
