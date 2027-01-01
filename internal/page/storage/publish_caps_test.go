//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/tenant"
)

// Uploads that each fit alone, sent at the same moment, must not pass the
// storage cap together.
func TestCreate_ConcurrentUploadsStayUnderStorageCap(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	s.WithEntitlements(newQuota(t, s, 100))
	ctx := ctxFor("race-bytes")
	body := bytes.Repeat([]byte("a"), 30)
	var wg sync.WaitGroup
	var ok atomic.Int32
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.create(ctx, bson.ObjectID{}, "", "p", body); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	used, err := s.StorageUsed(ctx, []string{tenant.MustGet(ctx)})
	require.NoError(t, err)
	assert.LessOrEqual(t, used, int64(100), "stored bytes must never pass the cap")
	assert.EqualValues(t, 3, ok.Load(), "exactly the uploads that fit")
	assert.EqualValues(t, int64(ok.Load())*30, used)

	// The lock is given back once every upload ended.
	n, err := s.locks().CountDocuments(context.Background(), bson.D{{Key: "tenantID", Value: "race-bytes"}})
	require.NoError(t, err)
	assert.Zero(t, n, "no lock is left behind")
}

// The page-count caps hold under the same race.
func TestCreate_ConcurrentUploadsStayUnderPageCap(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	ctx := ctxFor("race-count")
	task := bson.NewObjectID()
	var wg sync.WaitGroup
	for i := 0; i < page.MaxPerTask*2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.create(ctx, task, "HERO-1", "p", html) //nolint:errcheck // refusals are expected
		}()
	}
	wg.Wait()
	list, err := s.List(ctx, task)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(list), page.MaxPerTask)
	assert.Len(t, list, page.MaxPerTask, "the cap is filled, not undershot")
}

// An upload the caps refuse leaves no object in the store.
func TestCreate_RefusedUploadLeavesNoObject(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	spy, count := newSpy(t, s.blobs)
	s.use(spy)
	s.WithEntitlements(newQuota(t, s, 10))
	_, err := s.create(ctxFor("spy-cap"), bson.ObjectID{}, "", "p", bytes.Repeat([]byte("a"), 30))
	require.ErrorContains(t, err, "plan")
	assert.Zero(t, count(), "the object of a refused page is deleted again")
}
