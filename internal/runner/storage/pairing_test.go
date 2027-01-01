package storage

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

func redisPairings(t *testing.T) *PairingStore {
	t.Helper()
	mr := miniredis.RunT(t)
	return NewPairingStore(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
}

func TestPairingStore_SaveDecision_OnlyTheFirstDecisionWins(t *testing.T) {
	ctx := context.Background()
	s := redisPairings(t)
	p := &model.Pairing{Code: "ABCD1234", SecretHash: "h1", State: model.PairPending, Name: "mac"}
	ok, err := s.Create(ctx, p)
	require.NoError(t, err)
	require.True(t, ok)

	// Many owners click approve and deny at the same moment.
	const n = 20
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := *p
			d.State = model.PairDenied
			if i%2 == 0 {
				d.State, d.TenantID = model.PairApproved, "alice"
			}
			errs[i] = s.SaveDecision(ctx, &d)
		}()
	}
	wg.Wait()

	wins := 0
	for _, err := range errs {
		if err == nil {
			wins++
			continue
		}
		require.True(t, errors.Is(err, runner.ErrPairDecided), "a loser gets 'already decided', got %v", err)
	}
	require.Equal(t, 1, wins, "exactly one decision is stored")

	got, err := s.BySecretHash(ctx, "h1")
	require.NoError(t, err)
	require.NotEqual(t, model.PairPending, got.State)
	if got.State == model.PairApproved {
		require.Equal(t, "alice", got.TenantID, "an approval keeps its tenant")
	}
}

func TestPairingStore_SaveDecision_ExpiredIsNotBroughtBack(t *testing.T) {
	ctx := context.Background()
	s := redisPairings(t)
	err := s.SaveDecision(ctx, &model.Pairing{Code: "X", SecretHash: "gone", State: model.PairApproved})
	require.ErrorIs(t, err, runner.ErrPairNotFound)
}
