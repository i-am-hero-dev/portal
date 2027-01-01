package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

func TestDeferReason(t *testing.T) {
	f := newDepFixture()
	tk := f.add("DEMO-1", "todo")
	svc := f.service(t)
	set := func(in *task.UpdateInput) (*model.Task, error) {
		got, err := svc.Update(testCtx(), tk.ID.Hex(), in)
		if err == nil {
			f.tasks[tk.ID] = got
		}
		return got, err
	}
	day, other, none := "2026-12-20", "2026-12-27", ""
	why, long := "  needs a day\nof logs ", strings.Repeat("ї", maxDeferReason+1)

	_, err := set(&task.UpdateInput{DeferReason: &why})
	require.ErrorIs(t, err, task.ErrDeferReasonNoDate)

	got, err := set(&task.UpdateInput{DeferUntil: &day, DeferReason: &why})
	require.NoError(t, err)
	assert.Equal(t, "needs a day of logs", got.DeferReason, "one line, trimmed")

	_, err = set(&task.UpdateInput{DeferReason: &long})
	require.ErrorIs(t, err, task.ErrDeferReasonTooLong)

	got, err = set(&task.UpdateInput{DeferUntil: &other})
	require.NoError(t, err)
	assert.Equal(t, "needs a day of logs", got.DeferReason, "a new date keeps the reason")

	fresh := "something else"
	_, err = set(&task.UpdateInput{DeferUntil: &none, DeferReason: &fresh})
	require.ErrorIs(t, err, task.ErrDeferReasonNoDate, "a new reason is not dropped without a word")

	got, err = set(&task.UpdateInput{DeferUntil: &none, DeferReason: &why})
	require.NoError(t, err)
	assert.Nil(t, got.DeferUntil)
	assert.Empty(t, got.DeferReason, "the reason goes away with the date")
}

func TestCreate_DeferReason(t *testing.T) {
	tk := &model.Task{}
	require.ErrorIs(t, applyCreateGTDFields(tk, &task.CreateInput{DeferReason: "why"}), task.ErrDeferReasonNoDate)
	require.NoError(t, applyCreateGTDFields(tk, &task.CreateInput{DeferUntil: "2026-12-20", DeferReason: "why"}))
	assert.Equal(t, "why", tk.DeferReason)
	require.NoError(t, applyCreateGTDFields(tk, &task.CreateInput{DeferUntil: "2026-12-20"}))
	assert.Empty(t, tk.DeferReason)
}

// A repeating task waits for the same thing every time.
func TestDeferReason_NextOccurrenceKeepsIt(t *testing.T) {
	f, svc, created := repeatFixture(t)
	due := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	until := due.AddDate(0, 0, -2)
	tk := f.add("DEMO-1", "review")
	tk.DueAt, tk.DeferUntil, tk.DeferReason = &due, &until, "the report comes on Mondays"
	tk.Repeat = &model.RepeatState{Rule: model.RepeatRule{Every: 1, Unit: "month"}}

	done := "done"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	require.Len(t, *created, 1)
	require.NotNil(t, (*created)[0].DeferUntil)
	assert.Equal(t, "the report comes on Mondays", (*created)[0].DeferReason)
}
