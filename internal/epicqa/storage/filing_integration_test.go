//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func rounds(t *testing.T) *storage.Store {
	ses := dockermongo.DatabaseWith(t, func(s *mg.Session) error { return storage.New(s).EnsureIndexes(context.Background()) })
	return storage.New(ses)
}

// ended stores a round of the epic and ends it with the findings.
func ended(t *testing.T, s *storage.Store, ctx context.Context, epic bson.ObjectID, n int, state string, kinds ...string) *model.Round {
	t.Helper()
	r := &model.Round{ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), EpicID: epic, EpicKey: "DEMO-1", Number: n, State: model.StateWalking, RunID: bson.NewObjectID(), CreatedAt: utc.Now()}
	require.NoError(t, s.Add(ctx, r))
	var found []model.Finding
	for i, k := range kinds {
		found = append(found, model.Finding{Key: "DEMO-1/" + k + "/S1/" + string(rune('a'+i)) + r.ID.Hex()[20:], Kind: k})
	}
	ok, err := s.End(ctx, r.ID, &model.End{State: state, Findings: found}, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)
	got, err := s.ByID(ctx, r.ID)
	require.NoError(t, err)
	return got
}

// S5: the records are written in the update that ends the round: one pending for each
// defect, gap and beyond, none for noise; a stale or not_run round has none. The scan
// finds the waiting round, however old, and a legacy round without records is not found.
func TestStore_AcceptedAndRecordedInOneWrite(t *testing.T) {
	s := rounds(t)
	ctx := tenant.Set(t.Context(), "alice")
	epic := bson.NewObjectID()
	found := ended(t, s, ctx, epic, 1, model.StateFound, model.KindDefect, model.KindGap, model.KindBeyond, model.KindNoise)
	require.Len(t, found.Filings, 3)
	for _, f := range found.Filings {
		assert.Equal(t, model.FilingPending, f.State)
	}
	for i, state := range []string{model.StateStale, model.StateNotRun} {
		assert.Empty(t, ended(t, s, ctx, epic, i+2, state, model.KindDefect).Filings, state)
	}
	legacy := &model.Round{ID: bson.NewObjectID(), TenantID: "alice", EpicID: epic, Number: 9, State: model.StateFound, RunID: bson.NewObjectID(), CreatedAt: utc.Now().Add(-30 * 24 * time.Hour)}
	require.NoError(t, s.Add(ctx, legacy))

	waiting, err := s.Waiting(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, waiting, 1)
	assert.Equal(t, found.ID, waiting[0].ID)
	assert.Equal(t, "alice", waiting[0].TenantID)
}

// Settle moves a record once, never back, and leaves the round's state.
func TestStore_SettleMovesARecordOnce(t *testing.T) {
	s := rounds(t)
	ctx := tenant.Set(t.Context(), "alice")
	r := ended(t, s, ctx, bson.NewObjectID(), 1, model.StatePassed, model.KindBeyond)
	key, task := r.Filings[0].Key, bson.NewObjectID()
	ok, err := s.Settle(ctx, r.ID, key, &model.Filing{State: model.FilingFiled, TaskID: &task}, utc.Now())
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = s.Settle(ctx, r.ID, key, &model.Filing{State: model.FilingCancelled, Reason: "late"}, utc.Now())
	require.NoError(t, err)
	assert.False(t, ok, "a moved record stays")
	ok, err = s.Settle(tenant.Set(t.Context(), "bob"), r.ID, key, &model.Filing{State: model.FilingCancelled}, utc.Now())
	require.NoError(t, err)
	assert.False(t, ok, "another tenant moves nothing")
	got, err := s.ByID(ctx, r.ID)
	require.NoError(t, err)
	assert.Equal(t, model.StatePassed, got.State)
	assert.Equal(t, model.FilingFiled, got.Filings[0].State)
	assert.Equal(t, task, *got.Filings[0].TaskID)
}

// S18: the read for the close gate: pending ones with their kind and filed ones with their
// destination, of all rounds of the epic, none cancelled and none of another tenant.
func TestStore_TheReadForTheCloseGate(t *testing.T) {
	s := rounds(t)
	ctx, bob := tenant.Set(t.Context(), "alice"), tenant.Set(t.Context(), "bob")
	epic := bson.NewObjectID()
	older := ended(t, s, ctx, epic, 1, model.StateFound, model.KindDefect, model.KindGap, model.KindBeyond)
	task := bson.NewObjectID()
	_, err := s.Settle(ctx, older.ID, older.Filings[0].Key, &model.Filing{State: model.FilingFiled, TaskID: &task}, utc.Now())
	require.NoError(t, err)
	_, err = s.Settle(ctx, older.ID, older.Filings[2].Key, &model.Filing{State: model.FilingCancelled, Reason: "the epic is deleted"}, utc.Now())
	require.NoError(t, err)
	newer := ended(t, s, ctx, epic, 2, model.StatePassed, model.KindBeyond)
	ended(t, s, bob, epic, 1, model.StateFound, model.KindDefect)

	got, err := s.Unsettled(ctx, epic)
	require.NoError(t, err)
	want := map[string]string{older.Filings[0].Key: model.FilingFiled, older.Filings[1].Key: model.FilingPending, newer.Filings[0].Key: model.FilingPending}
	have := map[string]string{}
	for _, f := range got {
		have[f.Key] = f.State
		if f.State == model.FilingFiled {
			assert.Equal(t, task, *f.TaskID)
		} else {
			assert.NotEmpty(t, f.Kind)
		}
	}
	assert.Equal(t, want, have)
}

// The scan starts the rounds tried longest ago first: rounds that wait for good cannot keep
// a newer one from being tried.
func TestStore_WaitingStartsTheLongestUntriedFirst(t *testing.T) {
	s := rounds(t)
	ctx := tenant.Set(t.Context(), "alice")
	epic := bson.NewObjectID()
	old := ended(t, s, ctx, epic, 1, model.StateFound, model.KindDefect)
	newer := ended(t, s, ctx, epic, 2, model.StateFound, model.KindDefect)
	require.NoError(t, s.Tried(ctx, old.ID, utc.Now()))
	got, err := s.Waiting(t.Context(), 1)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, newer.ID, got[0].ID, "never tried comes first")
	require.NoError(t, s.Tried(ctx, newer.ID, utc.Now().Add(time.Second)))
	got, err = s.Waiting(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, old.ID, got[0].ID)
}
