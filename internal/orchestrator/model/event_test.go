package model

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestEvent_Silent(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		event Event
		want  bool
	}{
		"closed":                              {Event{Kind: EventClosed, Status: taskmodel.StatusDone}, true},
		"cancelled":                           {Event{Kind: EventClosed, Status: taskmodel.StatusCancelled}, true},
		"the last one of an epic":             {Event{Kind: EventClosed, Status: taskmodel.StatusDone, Leaves: true}, false},
		"an answer on a commit without an ok": {Event{Kind: EventAnswer, Status: taskmodel.StatusDone, Leaves: true}, false},
		"the goal is closed":                  {Event{Kind: EventClosed, TaskKey: "demo-1", Status: taskmodel.StatusDone}, false},
		"an answer on a closed task":          {Event{Kind: EventAnswer, Status: taskmodel.StatusDone}, true},
		"an answer on the closed goal":        {Event{Kind: EventAnswer, TaskKey: "DEMO-1", Status: taskmodel.StatusDone}, false},
		"an answer":                           {Event{Kind: EventAnswer, Status: taskmodel.StatusTodo}, false},
		"a command on a closed task":          {Event{Kind: EventCommand, Status: taskmodel.StatusDone}, false},
		"an ok on a closed task":              {Event{Kind: EventVerdict, Detail: taskmodel.ReviewOK, Status: taskmodel.StatusDone}, true},
		"an ok while it is worked on":         {Event{Kind: EventVerdict, Detail: taskmodel.ReviewOK, Status: taskmodel.StatusInProgress}, true},
		"an ok on a task that can be closed":  {Event{Kind: EventVerdict, Detail: taskmodel.ReviewOK, Status: taskmodel.StatusReview}, false},
		"a back on a closed task":             {Event{Kind: EventVerdict, Detail: taskmodel.ReviewBack, Status: taskmodel.StatusDone}, false},
		"the last merge, not closed yet":      {Event{Kind: EventMerged, Status: taskmodel.StatusReview, Leaves: true}, false},
		"the last merge, closed by iamhero":   {Event{Kind: EventMerged, Status: taskmodel.StatusDone, Leaves: true}, true},
		"a merge, another one is open":        {Event{Kind: EventMerged, Status: taskmodel.StatusReview}, true},
		"not merged":                          {Event{Kind: EventNotMerged, Status: taskmodel.StatusReview}, false},
		"not merged, and worked on":           {Event{Kind: EventNotMerged, Status: taskmodel.StatusInProgress}, true},
		"a conflict":                          {Event{Kind: EventConflict, Status: taskmodel.StatusInProgress}, false},
		"a conflict of a closed task":         {Event{Kind: EventConflict, Status: taskmodel.StatusDone}, true},
		"a back that waits, also of the goal": {Event{Kind: EventBack, TaskKey: "DEMO-1", Status: taskmodel.StatusHold, OnHold: true}, true},
		"handed over":                         {Event{Kind: EventReview, Status: taskmodel.StatusReview}, false},
	} {
		if tc.event.TaskKey == "" {
			tc.event.TaskKey = "DEMO-2"
		}
		assert.Equal(t, tc.want, tc.event.Silent("DEMO-1"), name)
	}
}
