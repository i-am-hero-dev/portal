//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/runner/proto"
)

func TestReport_Outcomes(t *testing.T) {
	for _, state := range []string{proto.RulesClean, proto.RulesFindings, proto.RulesSkipped} {
		f, rn := setup(t), machine("alice")
		f.queue(head, base)
		j := f.take(rn)
		require.NoError(t, f.report(rn, j, proto.RulesRunning, ""))
		require.NoError(t, f.report(rn, j, state, "rule: a.go"), state)
		got := f.read(j)
		assert.Equal(t, state, got.State)
		assert.NotNil(t, got.EndedAt)
		assert.Equal(t, state == proto.RulesFindings, got.Findings != "")
		assert.Nil(t, f.take(rn), "an outcome is final")
		for _, late := range []string{proto.RulesRunning, proto.RulesWaiting, proto.RulesError} {
			assert.ErrorIs(t, f.report(rn, j, late, "x"), rulescheck.ErrNotYours, late)
		}
		f.silence()
		assert.Nil(t, f.take(rn), "an outcome does not expire")
		assert.Equal(t, got, f.read(j))
	}
}

func TestReport_ALateReportIsRefused(t *testing.T) {
	f, rn := setup(t), machine("alice")
	f.queue(head, base)
	late := f.take(rn)
	f.silence()
	now := f.take(rn) // to the same machine again
	require.Greater(t, now.Lease, late.Lease)
	for _, state := range []string{proto.RulesRunning, proto.RulesWaiting, proto.RulesClean, proto.RulesError} {
		assert.ErrorIs(t, f.report(rn, late, state, "x"), rulescheck.ErrNotYours, state)
	}
	require.NoError(t, f.report(rn, now, proto.RulesClean, ""))
	assert.Equal(t, proto.RulesClean, f.read(now).State)
}

func TestReport_GivenBack(t *testing.T) {
	f, rn := setup(t), machine("alice")
	f.queue(head, base)
	for range 2 {
		require.NoError(t, f.report(rn, f.take(rn), proto.RulesError, "no disk"))
	}
	j := f.take(rn)
	require.NoError(t, f.report(rn, j, proto.RulesWaiting, ""))
	assert.Equal(t, []any{proto.RulesWaiting, 2}, []any{f.read(j).State, f.read(j).Tries}, "giving back used no try")

	j = f.take(rn)
	require.NoError(t, f.report(rn, j, proto.RulesRunning, ""))
	require.ErrorIs(t, f.report(rn, j, proto.RulesWaiting, ""), rulescheck.ErrNotYours, "it has started")
	require.NoError(t, f.report(rn, j, proto.RulesClean, ""), "the third try may still succeed")
}

func TestExpiry_ThirdFailureIsAnError(t *testing.T) {
	for name, silent := range map[string][]bool{"silent": {true, true, true}, "errors": {false, false, false}, "mixed": {false, true, false}} {
		t.Run(name, func(t *testing.T) {
			f, rn := setup(t), machine("alice")
			queued := f.queue(head, base)
			for _, quiet := range silent {
				j := f.take(rn)
				require.NotNil(t, j)
				if quiet {
					f.silence()
				} else {
					require.NoError(t, f.report(rn, j, proto.RulesError, "fetch failed"))
				}
			}
			assert.Nil(t, f.take(rn))
			got := f.read(queued)
			assert.Equal(t, proto.RulesError, got.State)
			assert.Empty(t, got.Findings)
			assert.NotEmpty(t, got.Reason)
		})
	}
}

func TestExpiry_ABeatInTimeKeepsTheJob(t *testing.T) {
	f, rn := setup(t), machine("alice")
	f.queue(head, base)
	j := f.take(rn)
	f.now = f.now.Add(rulescheck.Silence) // the last moment that counts
	require.NoError(t, f.report(rn, j, proto.RulesRunning, ""))
	f.now = f.now.Add(rulescheck.Silence)
	assert.Nil(t, f.take(machine("alice")))
	require.NoError(t, f.report(rn, j, proto.RulesClean, ""))
}
