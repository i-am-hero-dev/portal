//go:build integration

package storage_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Everything that a round ends with is read back by its run and as the newest one, and
// what the round started with stays.
func TestStore_AnEndedRoundReadsBack(t *testing.T) {
	s := rounds(t)
	ctx := tenant.Set(t.Context(), "alice")
	defect, gap := "DEMO-1/defect/S1/empty-title-accepted", "DEMO-1/gap/S2/sort-order"
	walked := []model.Walked{{Role: "owner", Steps: []string{"signed in", "opened the list"}}, {Role: "member", Steps: []string{"signed in"}}}
	for name, end := range map[string]model.End{
		"found, a gap with its question": {State: model.StateFound, Posted: true, Walked: walked, Findings: []model.Finding{{
			Key: gap, Kind: model.KindGap, Role: "member", Step: "opened the list", Item: "S2", Issue: "sort-order", What: "no order", Evidence: "HTTP 200", Caught: "unsure",
			Question: strings.Repeat("ї", 300), Proposal: strings.Repeat("є", 300),
		}}},
		"a later round with its rechecks": {State: model.StateFound, Posted: true, Walked: walked, Rechecks: []model.Recheck{
			{Key: defect, State: model.RecheckClosed, Evidence: "HTTP 422"}, {Key: gap, State: model.RecheckOpen, Evidence: "no order is said"},
		}},
		"stale by its build":    {State: model.StateStale, Reason: "the app was built at another commit", Built: strings.Repeat("b2", 20)},
		"stale by its contract": {State: model.StateStale, Reason: "the contract of the epic changed during the round"},
		"the walker could not":  {State: model.StateNotRun, Reason: "member could not sign in", Posted: true},
		"its run was lost":      {State: model.StateNotRun, Reason: "its computer went away"},
	} {
		t.Run(name, func(t *testing.T) {
			r := walking(bson.NewObjectID())
			r.Contract = model.Contract{Items: []model.Item{{ID: "S1", Text: "an empty title is refused"}}, Children: []model.Child{{Key: "DEMO-2", Moves: 1}}}
			r.Repo, r.SHA, r.Walker = "acme/shop", strings.Repeat("a1", 20), "claude-sonnet-5-6"
			r.Open = []model.Finding{{Key: defect, Kind: model.KindDefect}, {Key: gap, Kind: model.KindGap}}
			require.NoError(t, s.Add(ctx, r))
			at := utc.Now().Add(time.Minute).Truncate(time.Millisecond)
			ok, err := s.End(ctx, r.ID, &end, at)
			require.NoError(t, err)
			require.True(t, ok)

			got, err := s.ByRun(ctx, r.RunID)
			require.NoError(t, err)
			assert.Equal(t, end, model.End{State: got.State, Reason: got.Reason, Posted: got.Posted, Built: got.Built, Walked: got.Walked, Findings: got.Findings, Rechecks: got.Rechecks})
			require.NotNil(t, got.EndedAt)
			assert.True(t, at.Equal(*got.EndedAt))
			assert.Equal(t, r.Contract, got.Contract)
			assert.Equal(t, []string{r.Repo, r.SHA, r.Walker}, []string{got.Repo, got.SHA, got.Walker})
			assert.Equal(t, r.Open, got.Open)
			newest, err := s.Latest(ctx, r.EpicID, false)
			require.NoError(t, err)
			assert.Equal(t, got, newest)
		})
	}
}

// The newest round by its number, and the newest one that was checked: of this epic and
// of this tenant.
func TestStore_LatestOfTheEpic(t *testing.T) {
	s := rounds(t)
	ctx, bob := tenant.Set(t.Context(), "alice"), tenant.Set(t.Context(), "bob")
	epic := bson.NewObjectID()
	latest := func(checked bool) int {
		t.Helper()
		r, err := s.Latest(ctx, epic, checked)
		if err != nil {
			require.ErrorIs(t, err, epicqa.ErrNotFound)
			return 0
		}
		return r.Number
	}
	assert.Equal(t, []int{0, 0}, []int{latest(false), latest(true)}, "none yet")
	ended(t, s, ctx, bson.NewObjectID(), 7, model.StatePassed)
	ended(t, s, bob, epic, 8, model.StatePassed)
	assert.Equal(t, []int{0, 0}, []int{latest(false), latest(true)}, "another epic, another tenant")

	ended(t, s, ctx, epic, 2, model.StateFound)
	ended(t, s, ctx, epic, 1, model.StatePassed) // stored later, and not newer
	assert.Equal(t, []int{2, 2}, []int{latest(false), latest(true)})
	ended(t, s, ctx, epic, 3, model.StateStale)
	ended(t, s, ctx, epic, 4, model.StateNotRun)
	r := walking(epic)
	r.Number = 5
	require.NoError(t, s.Add(ctx, r))
	assert.Equal(t, []int{5, 2}, []int{latest(false), latest(true)})
	ok, err := s.End(ctx, r.ID, &model.End{State: model.StatePassed}, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, []int{5, 5}, []int{latest(false), latest(true)})
}

// The same result is posted again while the worker files: the filed record keeps its task,
// the other one waits on.
func TestStore_ALateEndLeavesWhatWasFiled(t *testing.T) {
	s := rounds(t)
	ctx := tenant.Set(t.Context(), "alice")
	for range 10 {
		r := ended(t, s, ctx, bson.NewObjectID(), 1, model.StateFound, model.KindDefect, model.KindBeyond)
		late, task := &model.End{State: r.State, Findings: r.Findings}, bson.NewObjectID()
		var wg sync.WaitGroup
		wg.Go(func() {
			ok, err := s.Settle(ctx, r.ID, r.Filings[0].Key, &model.Filing{State: model.FilingFiled, TaskID: &task}, utc.Now())
			assert.NoError(t, err)
			assert.True(t, ok)
		})
		wg.Go(func() { refusedEnd(t, s, r, late) })
		wg.Wait()
		refusedEnd(t, s, r, late) // and once more after it

		got, err := s.ByRun(ctx, r.RunID)
		require.NoError(t, err)
		require.Len(t, got.Filings, 2)
		assert.Equal(t, model.FilingFiled, got.Filings[0].State)
		require.NotNil(t, got.Filings[0].TaskID)
		assert.Equal(t, task, *got.Filings[0].TaskID)
		assert.Equal(t, r.Filings[1], got.Filings[1], "still pending")
	}
}

func refusedEnd(t *testing.T, s *storage.Store, r *model.Round, e *model.End) {
	t.Helper()
	ok, err := s.End(tenant.Set(t.Context(), r.TenantID), r.ID, e, utc.Now())
	assert.NoError(t, err)
	assert.False(t, ok, "the round had ended")
}
