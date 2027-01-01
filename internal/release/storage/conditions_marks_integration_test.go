//go:build integration

package storage

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/filltest"
	"iamhero.dev/pkg/tenant"
)

func marks(t *testing.T) *Marks {
	s := NewMarks(dockermongo.OwnDatabase(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

// atOnce runs f many times at the same moment and returns what each got.
func atOnce(f func() error) []error {
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = f() })
	}
	wg.Wait()
	return errs
}

func won(t *testing.T, errs []error, lost error) {
	t.Helper()
	n := 0
	for _, err := range errs {
		if err == nil {
			n++
			continue
		}
		require.ErrorIs(t, err, lost)
	}
	assert.Equal(t, 1, n)
}

// One rollback holds a commit once, also when cleared since and when it arrives at once.
func TestMarks_OneHoldPerRollback(t *testing.T) {
	ctx, s, project := tenant.Set(context.Background(), "alice"), marks(t), bson.NewObjectID()
	mark := func(id string) *model.Mark {
		return &model.Mark{ProjectID: project, Kind: model.KindHold, SHA: "a", RollbackID: id}
	}
	won(t, atOnce(func() error { return s.Add(ctx, mark("one")) }), release.ErrRollbackKnown)
	open, err := s.Open(ctx, project, []string{"a"})
	require.NoError(t, err)
	require.Len(t, open, 1)
	_, err = s.Clear(ctx, project, open[0].ID, &actor.Actor{ID: "alice"}, time.Now(), false)
	require.NoError(t, err)
	require.ErrorIs(t, s.Add(ctx, mark("one")), release.ErrRollbackKnown)
	require.NoError(t, s.Add(ctx, mark("two")))
	require.NoError(t, s.Add(ctx, mark("")))
	require.NoError(t, s.Add(ctx, mark("")), "holds of no rollback are not one")
	require.NoError(t, s.Add(tenant.Set(context.Background(), "bob"), mark("one")))
}

// One mark of a commit has the gate, in force or not.
func TestMarks_OneGatePerCommit(t *testing.T) {
	ctx, s, project := tenant.Set(context.Background(), "alice"), marks(t), bson.NewObjectID()
	who, now := &actor.Actor{ID: "alice", Name: "Alice", Type: actor.TypeUser}, time.Now()
	gated := func() error {
		return s.Add(ctx, &model.Mark{ProjectID: project, Kind: model.KindApproval, SHA: "a", RunGate: true})
	}
	plain := &model.Mark{ProjectID: project, Kind: model.KindApproval, SHA: "a"}
	require.NoError(t, s.Add(ctx, plain))
	_, err := s.Gate(ctx, project, "a")
	require.ErrorIs(t, err, release.ErrNoMark)
	won(t, atOnce(gated), release.ErrGateTaken)
	has, err := s.Gate(ctx, project, "a")
	require.NoError(t, err)

	_, err = s.Clear(ctx, project, plain.ID, who, now, true)
	require.ErrorIs(t, err, release.ErrGateTaken)
	_, err = s.Get(ctx, project, plain.ID)
	require.NoError(t, err, "nothing changed")

	out, err := s.Clear(ctx, project, has.ID, who, now, false)
	require.NoError(t, err)
	assert.False(t, out.RunGate, "given back")
	out, err = s.Clear(ctx, project, plain.ID, who, now, true)
	require.NoError(t, err)
	assert.Equal(t, []any{true, "alice", "Alice", actor.TypeUser, false}, []any{out.RunGate, out.ClearedByID, out.ClearedByName, out.ClearedByType, out.Open()})
	has, err = s.Gate(ctx, project, "a")
	require.NoError(t, err)
	assert.Equal(t, plain.ID, has.ID, "also when not in force")
	require.ErrorIs(t, gated(), release.ErrGateTaken)
}

func TestMarks_WhatIsInForceAndWithdrawn(t *testing.T) {
	ctx, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	s, project, now := marks(t), bson.NewObjectID(), time.Now()
	add := func(kind, sha string) *model.Mark {
		m := &model.Mark{ProjectID: project, Kind: kind, SHA: sha}
		require.NoError(t, s.Add(ctx, m))
		assert.Equal(t, "alice", m.TenantID)
		assert.False(t, m.ID.IsZero())
		return m
	}
	a, b := add(model.KindApproval, "a"), add(model.KindHold, "b")
	add(model.KindHold, "c")
	open, err := s.Open(ctx, project, []string{"a", "b"})
	require.NoError(t, err)
	require.Len(t, open, 2)
	assert.Equal(t, []bson.ObjectID{a.ID, b.ID}, []bson.ObjectID{open[0].ID, open[1].ID}, "the oldest first")
	_, err = s.Get(bob, project, a.ID)
	require.ErrorIs(t, err, release.ErrNoMark)
	_, err = s.Get(ctx, bson.NewObjectID(), a.ID)
	require.ErrorIs(t, err, release.ErrNoMark)
	_, err = s.Clear(bob, project, a.ID, &actor.Actor{}, now, false)
	require.ErrorIs(t, err, release.ErrNoMark)

	withdrawn := func(ctx context.Context, sha string) bool {
		t.Helper()
		no, werr := s.Withdrawn(ctx, project, sha)
		require.NoError(t, werr)
		return no
	}
	assert.False(t, withdrawn(ctx, "a"), "still in force")
	_, err = s.Clear(ctx, project, a.ID, &actor.Actor{Type: actor.TypeAgent}, now, false)
	require.NoError(t, err)
	assert.False(t, withdrawn(ctx, "a"), "an agent ended it")
	_, err = s.Clear(ctx, project, b.ID, &actor.Actor{Type: actor.TypeUser}, now, false)
	require.NoError(t, err)
	assert.False(t, withdrawn(ctx, "b"), "a hold is no approval")
	d := add(model.KindApproval, "d")
	_, err = s.Clear(ctx, project, d.ID, &actor.Actor{}, now, false)
	require.NoError(t, err)
	assert.True(t, withdrawn(ctx, "d"), "who does not say counts as a person")
	assert.False(t, withdrawn(bob, "d"))
	_, err = s.Clear(ctx, project, d.ID, &actor.Actor{}, now, false)
	require.ErrorIs(t, err, release.ErrNoMark, "cleared already")
	_, err = s.Get(ctx, project, d.ID)
	require.ErrorIs(t, err, release.ErrNoMark)
	open, err = s.Open(ctx, project, []string{"a", "b", "d"})
	require.NoError(t, err)
	assert.Empty(t, open)
}

// A mark is stored whole, and clearing it writes who and when and nothing else.
func TestMarks_EveryFieldIsStored(t *testing.T) {
	ctx, s := tenant.Set(context.Background(), "alice"), marks(t)
	full := &model.Mark{}
	filltest.Fill(full)
	full.ClearedAt = nil
	require.NoError(t, s.Add(ctx, full))
	got, err := s.Get(ctx, full.ProjectID, full.ID)
	require.NoError(t, err)
	assert.Equal(t, full, got)

	at, who := full.At.Add(time.Hour), &actor.Actor{ID: "bob", Name: "Bob", Type: actor.TypeUser}
	got, err = s.Clear(ctx, full.ProjectID, full.ID, who, at, false)
	require.NoError(t, err)
	want := *full
	want.ClearedAt, want.ClearedByID, want.ClearedByName, want.ClearedByType, want.RunGate = &at, who.ID, who.Name, who.Type, false
	assert.Equal(t, &want, got)
}

// Runs approve while a person withdraws: one of the two gets the gate, so no approval of a
// run is in force after a withdrawal.
func TestMarks_RunApprovalsRaceTheWithdrawal(t *testing.T) {
	ctx, s, project := tenant.Set(context.Background(), "alice"), marks(t), bson.NewObjectID()
	who := &actor.Actor{ID: "alice", Type: actor.TypeUser}
	for _, sha := range []string{"a", "b", "c", "d", "e", "f"} {
		mine := &model.Mark{ProjectID: project, Kind: model.KindApproval, SHA: sha}
		require.NoError(t, s.Add(ctx, mine))
		var wg sync.WaitGroup
		var cleared error
		runs := make([]error, 6)
		for i := range runs {
			wg.Go(func() {
				runs[i] = s.Add(ctx, &model.Mark{ProjectID: project, Kind: model.KindApproval, SHA: sha, RunGate: true})
			})
		}
		wg.Go(func() { _, cleared = s.Clear(ctx, project, mine.ID, who, time.Now(), true) })
		wg.Wait()
		added := 0
		for _, err := range runs {
			if err == nil {
				added++
				continue
			}
			require.ErrorIs(t, err, release.ErrGateTaken)
		}
		if cleared != nil {
			require.ErrorIs(t, cleared, release.ErrGateTaken)
			assert.Equal(t, 1, added, sha)
			continue
		}
		assert.Zero(t, added, sha)
	}
}
