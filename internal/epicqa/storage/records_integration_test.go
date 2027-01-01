//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The newest round ended without a decision: only the earlier unsettled defect stays.
func TestRecords_ARoundThatDecidesNothingClearsNothing(t *testing.T) {
	for _, state := range []string{model.StateStale, model.StateNotRun} {
		t.Run(state, func(t *testing.T) {
			s, ctx, epic := rounds(t), tenant.Set(t.Context(), "acme"), bson.NewObjectID()
			first := ended(t, s, ctx, epic, 1, model.StateFound, model.KindDefect)
			ended(t, s, ctx, epic, 2, state, model.KindDefect)

			got, err := s.Records(ctx, epic)
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, 1, got[0].Round)
			assert.Equal(t, first.Filings[0].Key, got[0].Key)
		})
	}
}

func TestRecords_KeepTheRoundAndSkipWhatIsCancelled(t *testing.T) {
	s, ctx, epic := rounds(t), tenant.Set(t.Context(), "acme"), bson.NewObjectID()
	first := ended(t, s, ctx, epic, 1, model.StateFound, model.KindDefect, model.KindGap)
	ok, err := s.Settle(ctx, first.ID, first.Filings[1].Key, &model.Filing{State: model.FilingCancelled, Reason: "gone"}, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)
	last := ended(t, s, ctx, epic, 2, model.StateFound, model.KindDefect)
	ended(t, s, ctx, bson.NewObjectID(), 1, model.StateFound, model.KindDefect)

	got, err := s.Records(ctx, epic)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, []int{1, 2}, []int{got[0].Round, got[1].Round})
	assert.Equal(t, []string{first.Filings[0].Key, last.Filings[0].Key}, []string{got[0].Key, got[1].Key})

	other, err := s.Records(tenant.Set(t.Context(), "example-org"), epic)
	require.NoError(t, err)
	assert.Empty(t, other)
}
