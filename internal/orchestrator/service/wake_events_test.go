package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestGathered(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	after := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	closed := func(kind model.EventKind, at int) model.Event {
		return model.Event{Kind: kind, TaskKey: "DEMO-1", Status: taskmodel.StatusDone, ClosedAt: after(50), At: after(at)}
	}
	verdict := func(at int) model.Event {
		return model.Event{Kind: model.EventVerdict, TaskKey: "DEMO-1", At: after(at)}
	}
	now := after(55)
	for name, tc := range map[string]struct {
		events []model.Event
		step   model.EventKind
		want   time.Time
	}{
		"a hand-over and the last closing of an epic": {events: []model.Event{closed(model.EventReview, 20), {Kind: model.EventClosed, TaskKey: "DEMO-1", Status: taskmodel.StatusDone, ClosedAt: after(50), At: after(50), Leaves: true}}, want: after(110)},
		"a closing long before does not count":        {events: []model.Event{closed(model.EventClosed, -300), verdict(50)}, want: after(110)},
		"handed over long before it was closed":       {events: []model.Event{closed(model.EventReview, -300), verdict(50)}, want: after(110)},
		"only what needs nobody":                      {events: []model.Event{closed(model.EventClosed, 50)}, want: now},
		"the same again and again":                    {events: []model.Event{verdict(0), verdict(25), verdict(50)}, want: after(60)},
		"an answer of the owner":                      {events: []model.Event{verdict(50), {Kind: model.EventAnswer, TaskKey: "DEMO-2", At: after(50)}}, want: now},
		"an old answer on a closed task":              {events: []model.Event{closed(model.EventAnswer, -300), {Kind: model.EventAnswer, TaskKey: "DEMO-2", Status: taskmodel.StatusDone, ClosedAt: after(-300), At: after(-290)}, verdict(50)}, want: after(110)},
		"an answer on the closed goal":                {events: []model.Event{verdict(50), {Kind: model.EventAnswer, TaskKey: "DEMO-9", Status: taskmodel.StatusDone, ClosedAt: after(-300), At: after(50)}}, want: now},
		"a command of the owner":                      {events: []model.Event{{Kind: model.EventCommand, TaskKey: "DEMO-2", At: after(50)}}, want: now},
		"a reviewer is free":                          {events: []model.Event{verdict(50), {Kind: model.EventReviewer, TaskKey: "DEMO-2", SessionID: "s1", At: after(52)}}, want: now},
		"turned on":                                   {events: []model.Event{verdict(50)}, step: model.EventOn, want: now},
		"another goal":                                {events: []model.Event{verdict(50)}, step: model.EventGoal, want: now},
		"resumed":                                     {events: []model.Event{verdict(50)}, step: model.EventResumed, want: now},
		"the heartbeat":                               {want: now},
	} {
		w := &wakeUp{events: stillOpen(tc.events, &model.Settings{}), step: tc.step, goal: "DEMO-9"}
		assert.Equal(t, tc.want, gathered(w, tc.events, now), name)
	}
}
