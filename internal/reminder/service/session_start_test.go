package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

func TestAllowStart(t *testing.T) {
	at := utc.Now()
	person := actor.WithPerson(context.Background(), "u1")
	agent := &taskmodel.Task{Tags: []taskmodel.TagPair{{Key: "agent"}}}
	ok := model.Reminder{At: &at, Cwd: "/work", Machine: "mac"}
	cron, noFolder, noMachine := ok, ok, ok
	cron.At, noFolder.Cwd, noMachine.Machine = nil, "", ""
	for name, c := range map[string]struct {
		ctx  context.Context
		task *taskmodel.Task
		r    model.Reminder
		want error
	}{
		"a person":         {person, agent, ok, nil},
		"an API token":     {context.Background(), agent, ok, reminder.ErrStartByPerson},
		"a repeating one":  {person, agent, cron, reminder.ErrStartOnce},
		"unknown folder":   {person, agent, noFolder, reminder.ErrStartNoFolder},
		"unknown computer": {person, agent, noMachine, reminder.ErrStartNoFolder},
		"not for an agent": {person, &taskmodel.Task{}, ok, reminder.ErrStartNotAgent},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, allowStart(c.ctx, c.task, &c.r))
			assert.Equal(t, c.want == nil, c.r.StartIfNone && c.r.StartBy == "u1")
		})
	}
}
