//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/tenant"
)

func TestReport_TheSameReportAgain(t *testing.T) {
	f, rn := setup(t), machine("alice")
	queued := f.queue(head, base)
	again := func(j *rulescheck.Job, state, text string) {
		t.Helper()
		require.NoError(t, f.report(rn, j, state, text))
		first := f.read(queued)
		f.silence()
		require.NoError(t, f.report(rn, j, state, text), "also long after")
		assert.Equal(t, first, f.read(queued))
	}
	early := f.take(rn)
	again(early, proto.RulesError, "fetch failed")
	second := f.take(rn)
	// The error of the first grant once more: that grant is over.
	before := f.read(queued)
	require.ErrorIs(t, f.report(rn, early, proto.RulesError, "fetch failed"), rulescheck.ErrNotYours)
	assert.Equal(t, before, f.read(queued))

	again(second, proto.RulesError, "fetch failed")
	again(f.take(rn), proto.RulesError, "fetch failed") // the third ends the job
	assert.Equal(t, proto.RulesError, f.read(queued).State)
}

func TestReport_AnotherOutcomeOfAFinishedJobIsRefused(t *testing.T) {
	f, rn := setup(t), machine("alice")
	f.queue(head, base)
	j := f.take(rn)
	require.NoError(t, f.report(rn, j, proto.RulesFindings, "rule: a.go"))
	first := f.read(j)
	require.NoError(t, f.report(rn, j, proto.RulesFindings, "rule: a.go"))
	assert.Equal(t, first, f.read(j))
	require.ErrorIs(t, f.report(rn, j, proto.RulesFindings, "rule: b.go"), rulescheck.ErrNotYours)
	require.ErrorIs(t, f.report(rn, j, proto.RulesClean, ""), rulescheck.ErrNotYours)
}

func TestQueue_EveryPartOfTheIdentityCounts(t *testing.T) {
	f, rn := setup(t), machine("alice")
	one := f.queue(head, base)
	taken := f.take(rn)
	require.NoError(t, f.report(rn, taken, proto.RulesClean, ""))
	kept := f.queue(head, base)
	assert.Equal(t, []any{one.ID, proto.RulesClean}, []any{kept.ID, kept.State}, "queued again after its result")

	same := rulescheck.Job{OwnerID: "alice", Repo: "acme/shop", Number: 3, Head: head, Base: base}
	for name, change := range map[string]func(*rulescheck.Job){
		"owner":  func(j *rulescheck.Job) { j.OwnerID = "bob" },
		"repo":   func(j *rulescheck.Job) { j.Repo = "acme/other" },
		"number": func(j *rulescheck.Job) { j.Number = 4 },
		"head":   func(j *rulescheck.Job) { j.Head = base },
		"base":   func(j *rulescheck.Job) { j.Base = head },
	} {
		in := same
		change(&in)
		got, err := f.s.Queue(f.ctx, &in)
		require.NoError(t, err)
		assert.NotEqual(t, one.ID, got.ID, name)
	}
	other, err := f.s.Queue(tenant.Set(t.Context(), "other"), &same)
	require.NoError(t, err)
	assert.NotEqual(t, one.ID, other.ID, "workspace")
}
