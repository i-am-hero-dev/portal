package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
)

// A hand-over whose move to review was never stored leaves a pending actual
// with no read behind it. The next hand-over overwrites it with its own
// generation: the stale generation can no longer complete anything, and the
// new one can.
func TestMarkPending_ANewHandOverReplacesAStalePendingMark(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	handOver(t, svc, tasks, task, "stale")
	handOver(t, svc, tasks, task, "fresh")
	require.NotNil(t, task.Tier)
	assert.Equal(t, "fresh", task.Tier.Actual.Gen)
	assert.Equal(t, tasktier.StatePending, task.Tier.Actual.State)

	ok, err := svc.RecordDiff(ctxAs(actor.TypeSystem), task, "stale", tasktier.Diff{NoCode: true}, "moved to review")
	require.NoError(t, err)
	assert.False(t, ok, "the stale generation completes nothing")

	ok, err = svc.RecordDiff(ctxAs(actor.TypeSystem), task, "fresh", tasktier.Diff{NoCode: true}, "moved to review")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, tasktier.StateNotApplicable, task.Tier.Actual.State)
}

// Staging writes nothing: the pending mark and its history entry sit on the
// task until the task storage stores them with the status.
func TestStagePending_WritesNothingItself(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	task.Tier = &tasktier.Values{Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"fix"}, Gen: "old"}}
	require.NoError(t, svc.StagePending(ctxAs(actor.TypeSystem), task, "new"))
	assert.Empty(t, tasks.changes, "nothing reached the task storage")
	require.NotNil(t, task.PendingTier)
	assert.Equal(t, "new", task.PendingTier.Actual.Gen)
	assert.Equal(t, tasktier.StatePending, task.PendingTier.Change.State)
}
