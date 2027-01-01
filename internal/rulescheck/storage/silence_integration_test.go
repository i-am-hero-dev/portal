//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/runner/proto"
)

// No machine asked since the lease went silent: the report itself finds that out.
func TestReport_AfterTheSilenceIsRefused(t *testing.T) {
	for _, state := range []string{proto.RulesRunning, proto.RulesWaiting, proto.RulesClean, proto.RulesError} {
		t.Run(state, func(t *testing.T) {
			f, rn := setup(t), machine("alice")
			queued := f.queue(head, base)
			for try := 1; try <= rulescheck.MaxTries; try++ {
				j := f.take(rn)
				require.NotNil(t, j)
				f.silence()
				require.ErrorIs(t, f.report(rn, j, state, "x"), rulescheck.ErrNotYours)
				assert.Equal(t, try, f.read(queued).Tries, "one failure each, none given back")
			}
			got := f.read(queued)
			assert.Equal(t, proto.RulesError, got.State)
			assert.Empty(t, got.Findings)
		})
	}
}

func TestExpire_WithoutAnybodyAsking(t *testing.T) {
	f, rn := setup(t), machine("alice")
	queued := f.queue(head, base)
	j := f.take(rn)
	require.NoError(t, f.Expire(context.Background(), f.now))
	assert.Equal(t, proto.RulesLeased, f.read(queued).State, "not silent yet")
	f.silence()
	var wg sync.WaitGroup
	for range 4 { // the sweep has no tenant; it runs beside polls
		wg.Go(func() { assert.NoError(t, f.Expire(context.Background(), f.now)) })
	}
	wg.Wait()
	require.ErrorIs(t, f.report(rn, j, proto.RulesClean, ""), rulescheck.ErrNotYours)
	got := f.read(queued)
	assert.Equal(t, []any{proto.RulesWaiting, 1}, []any{got.State, got.Tries})
}
