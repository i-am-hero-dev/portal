//go:build integration

package storage_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestQueue_OnePerHeadAndBase(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { f.queue(head, base); f.queue(head, head) })
	}
	wg.Wait()
	one, two := f.queue(head, base), f.queue(head, head)
	assert.NotEqual(t, one.ID, two.ID, "another base is another job")

	var mu sync.Mutex
	got := map[bson.ObjectID]int{}
	for range 8 {
		wg.Go(func() {
			rn := machine("alice")
			if j, err := f.s.Lease(f.ctx, rn, time.Millisecond, same(rn)); err == nil {
				mu.Lock()
				defer mu.Unlock()
				got[j.ID]++
			}
		})
	}
	wg.Wait()
	require.Equal(t, map[bson.ObjectID]int{one.ID: 1, two.ID: 1}, got)
}

func TestLease_TwoRunnersOneJob(t *testing.T) {
	f := setup(t)
	f.queue(head, base)
	var mu sync.Mutex
	taken := 0
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			rn := machine("alice")
			if _, err := f.s.Lease(f.ctx, rn, time.Millisecond, same(rn)); err == nil {
				mu.Lock()
				defer mu.Unlock()
				taken++
			}
		})
	}
	wg.Wait()
	assert.Equal(t, 1, taken)
}

func TestLease_OnlyAMachineOfTheOwnerThatHoldsTheRepo(t *testing.T) {
	f := setup(t)
	f.queue(head, base)
	stranger, off, bare, moved := machine("bob"), machine("alice"), machine("alice"), machine("alice")
	off.Status.TestJobs, moved.TenantID = false, "other"
	bare.Status.Checkouts = []model.Checkout{{Repo: "acme/other"}}
	for _, rn := range []*model.Runner{stranger, off, bare, moved} {
		_, err := f.s.Lease(f.ctx, rn, time.Millisecond, same(rn))
		assert.ErrorIs(t, err, rulescheck.ErrNoJob)
	}
	rn := machine("alice")
	j := f.take(rn)
	require.NotNil(t, j)
	require.ErrorIs(t, f.report(machine("alice"), j, proto.RulesClean, ""), rulescheck.ErrNotYours, "the lease is another machine's")
}
