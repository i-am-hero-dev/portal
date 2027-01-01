package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func day(m time.Month, d int) time.Time { return time.Date(2026, m, d, 9, 0, 0, 0, time.UTC) }

func ptr(t time.Time) *time.Time { return &t }

func TestRepeatRule_NextDates(t *testing.T) {
	completed := day(12, 3)
	tests := []struct {
		name               string
		rule               model.RepeatRule
		task               model.Task
		wantDefer, wantDue *time.Time
	}{
		{
			name:    "fixed monthly schedule from due",
			rule:    model.RepeatRule{Every: 1, Unit: "month", From: "due"},
			task:    model.Task{DueAt: ptr(day(12, 1))},
			wantDue: ptr(day(1, 1).AddDate(1, 0, 0)),
		},
		{
			name:      "defer keeps its distance to due",
			rule:      model.RepeatRule{Every: 1, Unit: "week", From: "due"},
			task:      model.Task{DueAt: ptr(day(12, 5)), DeferUntil: ptr(day(12, 3))},
			wantDue:   ptr(day(12, 12)),
			wantDefer: ptr(day(12, 10)),
		},
		{
			name:      "from completion restarts the interval and waits for it",
			rule:      model.RepeatRule{Every: 2, Unit: "day", From: "completion"},
			task:      model.Task{DueAt: ptr(day(11, 20))},
			wantDue:   ptr(day(12, 5)),
			wantDefer: ptr(day(12, 5)),
		},
		{
			name:      "defer only, from completion",
			rule:      model.RepeatRule{Every: 1, Unit: "week", From: "completion"},
			task:      model.Task{DeferUntil: ptr(day(11, 1))},
			wantDefer: ptr(day(12, 10)),
		},
		{
			name:      "a week after it is done, with no dates",
			rule:      model.RepeatRule{Every: 1, Unit: "week", From: "completion"},
			task:      model.Task{},
			wantDefer: ptr(day(12, 10)),
		},
		{
			name:      "no dates wait for the interval also on the due schedule",
			rule:      model.RepeatRule{Every: 1, Unit: "day", From: "due"},
			task:      model.Task{},
			wantDefer: ptr(day(12, 4)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotDefer, gotDue := tt.rule.NextDates(&tt.task, completed)
			assert.Equal(t, tt.wantDefer, gotDefer)
			assert.Equal(t, tt.wantDue, gotDue)
		})
	}
}

func TestRepeatRule_Validate(t *testing.T) {
	r := model.RepeatRule{Every: 1, Unit: "week"}
	require.NoError(t, r.Validate())
	assert.Equal(t, "due", r.From, "defaults to due")
	for _, bad := range []model.RepeatRule{{Every: 0, Unit: "day"}, {Every: 1, Unit: "fortnight"}, {Every: 1, Unit: "day", From: "start"}} {
		assert.Error(t, bad.Validate())
	}
}
