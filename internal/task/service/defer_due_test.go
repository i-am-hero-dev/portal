package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

func TestCheckDeferBeforeDue(t *testing.T) {
	for name, tc := range map[string]struct {
		deferUntil, due string
		refused         string // the dates named in the error, "" = accepted
	}{
		"earlier":                      {"2027-01-01", "2027-06-01", ""},
		"same day":                     {"2027-01-01", "2027-01-01", ""},
		"later that day, due all day":  {"2027-01-01T15:00:00Z", "2027-01-01", ""},
		"same moment":                  {"2027-01-01T09:00:00Z", "2027-01-01T09:00:00Z", ""},
		"next day":                     {"2027-01-02", "2027-01-01", "defer 2027-01-02, due 2027-01-01"},
		"later that day, due at nine":  {"2027-01-01T15:00:00Z", "2027-01-01T09:00:00Z", "defer 2027-01-01 15:00 UTC, due 2027-01-01 09:00 UTC"},
		"another zone, before the due": {"2027-01-02T01:00:00+03:00", "2027-01-01T23:00:00Z", ""},
		"no due":                       {"2027-01-02", "", ""},
		"no defer":                     {"", "2027-01-01", ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := applyCreateGTDFields(&model.Task{}, &task.CreateInput{DeferUntil: tc.deferUntil, DueAt: tc.due})
			if tc.refused == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, task.ErrDeferAfterDue)
			assert.ErrorContains(t, err, tc.refused)
		})
	}
}

func TestUpdate_DeferAfterDue(t *testing.T) {
	f := newDepFixture()
	tk := f.add("DEMO-1", "todo")
	due := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	tk.DueAt = &due
	svc := f.service(t)
	set := func(in *task.UpdateInput) error {
		cp := *f.tasks[tk.ID]
		got, err := svc.Update(testCtx(), tk.ID.Hex(), in)
		if err != nil {
			f.tasks[tk.ID] = &cp // the fixture hands out its own copy
			return err
		}
		f.tasks[tk.ID] = got
		return nil
	}
	june, july, none, title := "2027-06-01", "2027-07-01", "", "new title"

	require.ErrorIs(t, set(&task.UpdateInput{DeferUntil: &june}), task.ErrDeferAfterDue)
	require.NoError(t, set(&task.UpdateInput{DeferUntil: &june, DueAt: &july}), "both dates move in one call")
	early := "2027-02-01"
	require.ErrorIs(t, set(&task.UpdateInput{DueAt: &early}), task.ErrDeferAfterDue, "the due date is checked too")

	// A task that has such dates from before is still editable, and one date can go.
	f.tasks[tk.ID].DueAt = &due
	require.NoError(t, set(&task.UpdateInput{Title: &title}))
	same := "2027-01-01"
	require.NoError(t, set(&task.UpdateInput{DeferUntil: &june, DueAt: &same}), "the same dates sent again")
	require.NoError(t, set(&task.UpdateInput{DeferUntil: &none}))
}

// A repeating task that already has such dates must not stop repeating.
func TestDeferAfterDue_StillRepeats(t *testing.T) {
	f, svc, created := repeatFixture(t)
	due := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	until := due.AddDate(0, 0, 5)
	tk := f.add("DEMO-1", "review")
	tk.DueAt, tk.DeferUntil = &due, &until
	tk.Repeat = &model.RepeatState{Rule: model.RepeatRule{Every: 1, Unit: "month", From: model.RepeatFromDue}}

	done := "done"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	require.Len(t, *created, 1)
	assert.Equal(t, "2027-01-15", (*created)[0].DeferUntil.Format(time.DateOnly))
}
