package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// HERO-41: a repeating parent finished by its last subtask schedules its
// next occurrence once, like one ticked off by hand.
func TestTaskService_AutoComplete_RepeatingParentSpawnsNext(t *testing.T) {
	f, svc, created := repeatFixture(t)
	due := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	parent := f.add("HERO-1", "in_progress")
	parent.DueAt = &due
	_, err := svc.Update(testCtx(), parent.ID.Hex(), &task.UpdateInput{Repeat: &taskmodel.RepeatRule{Every: 1, Unit: "week"}})
	require.NoError(t, err)

	require.NoError(t, svc.checkParentAutoComplete(testCtx(), parent.ID))
	require.Len(t, *created, 1)
	assert.Equal(t, time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), (*created)[0].DueAt.UTC())
	require.NotNil(t, f.tasks[parent.ID].Repeat.NextID)

	// A second check on the already-done parent creates nothing more.
	require.NoError(t, svc.checkParentAutoComplete(testCtx(), parent.ID))
	assert.Len(t, *created, 1)
}
