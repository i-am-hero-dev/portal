//go:build integration

package storage_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func walking(epic bson.ObjectID) *model.Round {
	return &model.Round{ID: bson.NewObjectID(), TenantID: "alice", EpicID: epic, EpicKey: "DEMO-1", Number: 1, State: model.StateWalking, RunID: bson.NewObjectID(), CreatedAt: utc.Now()}
}

func TestStore_OneRoundOfTwoStartsAtOnce(t *testing.T) {
	s := rounds(t)
	ctx, epic := tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	errs := make([]error, 6)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = s.Add(ctx, walking(epic)) })
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
			continue
		}
		require.ErrorIs(t, err, epicqa.ErrTaken)
	}
	assert.Equal(t, 1, won)
}

// Of two ends at once one counts, and the round has the result and the records of that one.
func TestStore_ARoundEndsOnce(t *testing.T) {
	s := rounds(t)
	ctx := tenant.Set(t.Context(), "alice")
	r := walking(bson.NewObjectID())
	require.NoError(t, s.Add(ctx, r))
	long := model.Finding{Key: "DEMO-1/gap/S2/sort-order", Kind: model.KindGap, Question: strings.Repeat("ї", 300), Proposal: strings.Repeat("є", 300)}
	first := &model.End{State: model.StateFound, Posted: true, Findings: []model.Finding{long}}

	ends := []*model.End{first, {State: model.StatePassed, Posted: true}}
	won := make([]bool, len(ends))
	var wg sync.WaitGroup
	for i, e := range ends {
		wg.Go(func() {
			ok, err := s.End(ctx, r.ID, e, utc.Now())
			assert.NoError(t, err)
			won[i] = ok
		})
	}
	wg.Wait()
	require.NotEqual(t, won[0], won[1], "one of the two")
	got, err := s.ByRun(ctx, r.RunID)
	require.NoError(t, err)
	kept := ends[0]
	if won[1] {
		kept = ends[1]
	}
	assert.Equal(t, kept.State, got.State)
	assert.Len(t, got.Findings, len(kept.Findings))
	if won[0] {
		assert.Equal(t, []string{long.Question, long.Proposal}, []string{got.Findings[0].Question, got.Findings[0].Proposal})
		require.Len(t, got.Filings, 1)
		assert.Equal(t, model.FilingPending, got.Filings[0].State)
	}
	_, err = s.ByRun(ctx, bson.NewObjectID())
	require.ErrorIs(t, err, epicqa.ErrNotFound)
}
