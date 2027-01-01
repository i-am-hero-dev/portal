package model

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMissed(t *testing.T) {
	l := NewLog([]Reason{
		{Kind: EventVerdict, TaskKey: "DEMO-1"}, {Kind: EventBack, TaskKey: "DEMO-1"},
		{Kind: EventNobody, TaskKey: "DEMO-12"},
		{Kind: EventVerdict, TaskKey: "DEMO-3", Who: "s1"}, {Kind: EventBack, TaskKey: "DEMO-3", Who: "s1"}, {Kind: EventBack, TaskKey: "DEMO-7", Who: "claimed"},
		{Kind: EventReady, TaskKey: "DEMO-4"}, {Kind: EventClosed, TaskKey: "DEMO-5"}, {Kind: EventReview, TaskKey: "DEMO-6"},
		{Kind: EventHoldsMain, Who: "a1b2c3d"}, {Kind: EventHeartbeat}, {Kind: EventIdle},
	})
	assert.Equal(t, []string{"DEMO-1", "DEMO-12"}, l.MissedBy(nil, nil), "once each; one that a session has, and news, need nobody")
	assert.Equal(t, []string{"DEMO-12"}, l.MissedBy(nil, map[string]bool{"DEMO-1": true}), "a key is no prefix of another")
	assert.Empty(t, NewLog(nil).MissedBy(nil, nil))
}

// The owner's answer on a task whose back waits still asks for a step.
func TestMissed_ABackThatWaits(t *testing.T) {
	back := []Reason{{Kind: EventVerdict, TaskKey: "DEMO-1", Who: WhoHold}, {Kind: EventBack, TaskKey: "DEMO-1", Who: WhoHold}}
	assert.Empty(t, NewLog(back).MissedBy(nil, nil))
	assert.Equal(t, []string{"DEMO-1"}, NewLog(slices.Concat(back, []Reason{{Kind: EventAnswer, TaskKey: "DEMO-1"}})).MissedBy(nil, nil))
}

// Only 30 reasons are shown, but none of the tasks gets lost.
func TestMissed_MoreThanTheLogShows(t *testing.T) {
	woke := make([]Reason, 0, MaxReasons+1)
	for n := range MaxReasons + 1 {
		woke = append(woke, Reason{Kind: EventNobody, TaskKey: fmt.Sprintf("DEMO-%d", n+1)})
	}
	l := NewLog(woke)
	assert.Len(t, l.Woke, MaxReasons)
	assert.Len(t, l.MissedBy(nil, nil), MaxReasons+1)
	assert.Contains(t, l.MissedBy(nil, nil), "DEMO-1")
}

func TestMissed_ReadyAndHandedOver(t *testing.T) {
	l := NewLog([]Reason{
		{Kind: EventReview, TaskKey: "DEMO-1", Asks: true}, {Kind: EventReview, TaskKey: "DEMO-2"},
		{Kind: EventReady, TaskKey: "DEMO-3", Asks: true}, {Kind: EventReady, TaskKey: "DEMO-4", Asks: true}, {Kind: EventReady, TaskKey: "DEMO-5"},
	})
	assert.Equal(t, []string{"DEMO-1"}, l.MissedBy(nil, nil), "nobody is free")
	l.FreeSessions = []string{"a"}
	assert.Equal(t, []string{"DEMO-1", "DEMO-3", "DEMO-4"}, l.MissedBy(nil, nil))
}

func TestMissed_WhoIsLeft(t *testing.T) {
	step := func(tool, task, session string) Step {
		return Step{Tool: tool, TaskKey: task, SessionID: session, Who: "a name"}
	}
	refused := step("assign_task", "DEMO-4", "a")
	refused.Error = "refused"
	for name, c := range map[string]struct {
		free  []string
		steps []Step
		left  bool
	}{
		"nothing given":              {[]string{"a"}, nil, true},
		"the only one has work":      {[]string{"a"}, []Step{step("assign_task", "DEMO-4", "a")}, false},
		"one of two":                 {[]string{"a", "b"}, []Step{step("assign_task", "DEMO-4", "a")}, true},
		"both":                       {[]string{"a", "b"}, []Step{step("assign_task", "DEMO-4", "a"), step("assign_task", "DEMO-5", "b")}, false},
		"two for the same one":       {[]string{"a", "b"}, []Step{step("assign_task", "DEMO-4", "a"), step("assign_task", "DEMO-5", "a")}, true},
		"a busy one got it":          {[]string{"a"}, []Step{step("assign_task", "DEMO-4", "busy")}, true},
		"an id that begins the same": {[]string{"ab"}, []Step{step("assign_task", "DEMO-4", "a")}, true},
		"a run needs no session":     {[]string{"a"}, []Step{step("start_run", "DEMO-4", "")}, true},
		"it reviews":                 {[]string{"a"}, []Step{step("start_review", "DEMO-4", "a")}, false},
		"a hosted review":            {[]string{"a"}, []Step{step("start_review", "DEMO-4", "")}, true},
		"refused":                    {[]string{"a"}, []Step{refused}, true},
		"taken back":                 {[]string{"a"}, []Step{step("assign_task", "DEMO-4", "a"), step("unassign_task", "DEMO-4", "a")}, true},
		"given to another one":       {[]string{"a"}, []Step{step("assign_task", "DEMO-4", "a"), step("unassign_task", "DEMO-4", "a"), step("assign_task", "DEMO-4", "busy")}, true},
		"the review was ended":       {[]string{"a"}, []Step{step("start_review", "DEMO-4", "a"), step("end_review", "DEMO-4", "")}, true},
		"another one reviews it":     {[]string{"a"}, []Step{step("assign_task", "DEMO-4", "a"), step("start_review", "DEMO-4", "b")}, false},
		"a hosted review of it":      {[]string{"a"}, []Step{step("assign_task", "DEMO-4", "a"), step("start_review", "DEMO-4", "")}, false},
		"a review of it was ended":   {[]string{"a"}, []Step{step("assign_task", "DEMO-4", "a"), step("end_review", "DEMO-4", "")}, false},
		"nobody was free":            {nil, []Step{step("assign_task", "DEMO-4", "busy")}, false},
	} {
		l := NewLog([]Reason{{Kind: EventReady, TaskKey: "DEMO-3", Asks: true}})
		l.FreeSessions = c.free
		assert.Equal(t, c.left, len(l.MissedBy(c.steps, nil)) == 1, name)
	}
}
