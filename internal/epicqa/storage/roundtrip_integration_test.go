//go:build integration

package storage_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/tenant"
)

// filled fails on a field that the test left empty, so that a new one has to be
// written and read back here too.
func filled(t *testing.T, v any) {
	t.Helper()
	s := reflect.ValueOf(v)
	for i := range s.NumField() {
		require.False(t, s.Field(i).IsZero(), "%s is not filled", s.Type().Field(i).Name)
	}
}

// Every field of a round is read back as it was added, and every field of its end
// as it was written.
func TestStore_ARoundIsReadBackWhole(t *testing.T) {
	s := rounds(t)
	ctx := tenant.Set(t.Context(), "alice")
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	finding := model.Finding{
		Key: "DEMO-1/gap/S1/sort", Kind: model.KindGap, Role: "owner", Step: "opened", Item: "S1", Issue: "sort",
		What: "seen", Evidence: "HTTP 200", Caught: "unsure", Question: "Which order?", Proposal: "By name.", Decided: "Q1",
	}
	filled(t, finding)
	r := &model.Round{
		ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "alice", ProjectID: bson.NewObjectID(), EpicID: bson.NewObjectID(), EpicKey: "DEMO-1",
		Number: 2, State: model.StateWalking, Reason: "why", Repo: "acme/shop", SHA: "abc", Walker: "claude-sonnet-5-6",
		Contract: model.Contract{Items: []model.Item{{ID: "S1", Kind: model.ItemScenario, Text: "text"}}, Children: []model.Child{{Key: "DEMO-2", Moves: 3}}},
		Roles:    []model.Role{{Name: "owner", Login: "/demo"}}, RunID: bson.NewObjectID(), After: 1, Open: []model.Finding{finding},
		Walked: []model.Walked{{Role: "owner", Steps: []string{"a"}}}, Posted: true, Built: "def", Findings: []model.Finding{finding},
		Rechecks:      []model.Recheck{{Key: "k", State: model.RecheckOpen, Evidence: "e"}},
		Filings:       []model.Filing{{Key: "k", Kind: model.KindGap, State: model.FilingPending, Carried: true}},
		FilingTriedAt: &at, CreatedAt: at, EndedAt: &at, MarkOwed: true,
	}
	filled(t, *r)
	require.NoError(t, s.Add(ctx, r))
	got, err := s.ByRun(ctx, r.RunID)
	require.NoError(t, err)
	require.Equal(t, r, got)

	end := &model.End{
		State: model.StateFound, Reason: "other", Posted: true, Built: "fed",
		Walked: []model.Walked{{Role: "member", Steps: []string{"b"}}}, Findings: []model.Finding{finding},
		Rechecks: []model.Recheck{{Key: "k2", State: model.RecheckClosed, Evidence: "e2"}},
		Carried:  []model.Filing{{Key: "k3", Kind: model.KindDefect, State: model.FilingPending, Carried: true}},
	}
	filled(t, *end)
	later := at.Add(time.Hour)
	ok, err := s.End(ctx, r.ID, end, later)
	require.NoError(t, err)
	require.True(t, ok)
	want := *r
	want.State, want.Reason, want.Posted, want.Built, want.Walked, want.Findings, want.Rechecks, want.EndedAt =
		end.State, end.Reason, end.Posted, end.Built, end.Walked, end.Findings, end.Rechecks, &later
	want.Filings = end.Filings()
	got, err = s.ByRun(ctx, r.RunID)
	require.NoError(t, err)
	require.Equal(t, &want, got)

	ok, err = s.End(ctx, r.ID, end, later)
	require.NoError(t, err)
	require.False(t, ok, "a round ends once")
}

// The latest round is the one with the highest number, and the latest checked one
// is the newest that passed or found something.
func TestStore_LatestRound(t *testing.T) {
	s := rounds(t)
	ctx := tenant.Set(t.Context(), "alice")
	epic := bson.NewObjectID()
	_, err := s.Latest(ctx, epic, false)
	require.ErrorIs(t, err, epicqa.ErrNotFound)
	found := ended(t, s, ctx, epic, 1, model.StateFound, model.KindDefect)
	stale := ended(t, s, ctx, epic, 2, model.StateStale)
	for checked, want := range map[bool]bson.ObjectID{false: stale.ID, true: found.ID} {
		got, err := s.Latest(ctx, epic, checked)
		require.NoError(t, err)
		require.Equal(t, want, got.ID, "checked=%v", checked)
	}
	_, err = s.Latest(tenant.Set(t.Context(), "bob"), epic, false)
	require.ErrorIs(t, err, epicqa.ErrNotFound)
}
