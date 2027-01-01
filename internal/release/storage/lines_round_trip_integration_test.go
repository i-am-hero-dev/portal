//go:build integration

package storage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/filltest"
	"iamhero.dev/pkg/tenant"
)

// A read of a branch stores everything that it found: what it does not write is named
// here, so a new field of a line is written by the read or is added to this list.
func TestLines_EveryFieldOfAReadIsStored(t *testing.T) {
	ctx, s := tenant.Set(context.Background(), "alice"), lines(t)
	full := &model.Line{}
	filltest.Fill(full)
	stored := func() *model.Line {
		t.Helper()
		l, err := s.Get(ctx, full.ProjectID)
		require.NoError(t, err)
		return l
	}
	require.NoError(t, s.SetProduction(ctx, full.ProjectID, full.Repo, full.Production, full.ProductionAt))
	made := stored()
	assert.Equal(t, &model.Line{ID: made.ID, TenantID: "alice", ProjectID: full.ProjectID, Repo: full.Repo,
		Production: full.Production, ProductionAt: full.ProductionAt}, made)
	require.NoError(t, s.SetChecks(ctx, full.ProjectID, full.Checks, full.ChecksFrom))
	_, err := s.AddHead(context.Background(), full.Repo, "head")
	require.NoError(t, err)
	_, err = s.CheckFinished(context.Background(), full.Repo, "head", full.Checks[0])
	require.NoError(t, err)
	require.NoError(t, s.SaveProblem(ctx, full.ProjectID, "GitHub is down"))
	before := stored()

	require.NoError(t, s.SaveRead(ctx, full))
	want := *full
	want.ID, want.TenantID, want.Problem = before.ID, "alice", ""
	want.Production, want.ProductionAt = before.Production, before.ProductionAt
	want.Checks, want.ChecksFrom, want.ChecksAddedAt = before.Checks, before.ChecksFrom, before.ChecksAddedAt
	want.Heads, want.CheckNotes, want.NotesLostAt = before.Heads, before.CheckNotes, before.NotesLostAt
	after := stored()
	assert.Equal(t, &want, after)

	// The lines of a repo are read without their commits, and with all the rest.
	got, err := s.OfRepo(context.Background(), full.Repo)
	require.NoError(t, err)
	require.Len(t, got, 1)
	after.Commits = nil
	assert.Equal(t, *after, got[0])
}
