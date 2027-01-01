package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
)

func TestParseDate(t *testing.T) {
	d, err := ParseDate("2026-12-01")
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), *d)

	d, err = ParseDate("2026-12-01T10:00:00+02:00")
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), *d)

	d, err = ParseDate("  ")
	require.NoError(t, err)
	assert.Nil(t, d)

	_, err = ParseDate("next friday")
	require.Error(t, err)
}

func TestTaskService_Update_GTDFieldsAndCompletedAt(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "review")
	svc := f.service(t)

	due, flag := "2026-12-24", true
	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{DueAt: &due, Flagged: &flag})
	require.NoError(t, err)
	assert.Equal(t, 24, got.DueAt.Day())
	assert.True(t, got.Flagged)
	assert.Nil(t, got.CompletedAt)
	f.tasks[tk.ID] = got

	done := "done"
	got, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	require.NotNil(t, got.CompletedAt, "stamped on entering done")
	f.tasks[tk.ID] = got

	back, clear := "review", ""
	got, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &back, DueAt: &clear})
	require.NoError(t, err)
	assert.Nil(t, got.CompletedAt, "cleared on leaving done")
	assert.Nil(t, got.DueAt, "empty string clears the date")

	bad := "someday"
	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{DeferUntil: &bad})
	requireValidation(t, err)
}

func TestTaskService_Update_CheckoffSkipsWorkflowButNotDependencies(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "todo")
	svc := f.service(t)

	done := "done"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.ErrorIs(t, err, task.ErrInvalidTransition, "todo -> done is not in the default workflow")

	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done, Checkoff: true})
	require.NoError(t, err)
	assert.Equal(t, "done", got.Status)
	assert.NotNil(t, got.CompletedAt)

	open := f.add("HERO-2", "todo")
	blocked := f.add("HERO-3", "todo", open.ID)
	_, err = svc.Update(testCtx(), blocked.ID.Hex(), &task.UpdateInput{Status: &done, Checkoff: true})
	requireValidation(t, err)

	bogus := "archived"
	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &bogus, Checkoff: true})
	require.ErrorIs(t, err, task.ErrInvalidStatus)
}

func TestTaskService_Update_DoneKeepsOptionalNote(t *testing.T) {
	f := newDepFixture()
	svc := f.service(t)
	done, note := "done", "  fixed it in passing  "

	got, err := svc.Update(testCtx(), f.add("HERO-1", "todo").ID.Hex(), &task.UpdateInput{Status: &done, Reason: &note, Checkoff: true})
	require.NoError(t, err)
	last := got.StatusHistory[len(got.StatusHistory)-1]
	assert.Equal(t, "fixed it in passing", last.Reason)

	empty := ""
	got, err = svc.Update(testCtx(), f.add("HERO-2", "todo").ID.Hex(), &task.UpdateInput{Status: &done, Reason: &empty, Checkoff: true})
	require.NoError(t, err)
	assert.Empty(t, got.StatusHistory[len(got.StatusHistory)-1].Reason, "the note is optional")
}
