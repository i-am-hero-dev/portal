package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The approved task goes first, before the backs and the tasks to start.
func TestHandWork_ApprovedBeforeABackAndANewTask(t *testing.T) {
	r := newHand(t, "one")
	back := r.back("DEMO-81", taskmodel.PriorityHigh, "")
	r.startable("DEMO-90", taskmodel.PriorityHigh)
	approved := r.startable("DEMO-91", taskmodel.PriorityLow)
	r.steps[approved.ID], r.pulls = orchestrator.StepApproved, 1
	r.sees("one")
	r.gives("one", approved)
	r.sees()
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-91"}, r.takers())
	r.reason(back.Task, "No session for tasks is free")
}

// Inside one step the priority decides, then the older task.
func TestCompareWork(t *testing.T) {
	now := utc.Now()
	task := func(priority string, age time.Duration) *taskmodel.Task {
		return &taskmodel.Task{Priority: priority, CreatedAt: now.Add(-age)}
	}
	old, young, high := task("low", time.Hour), task("low", time.Minute), task("high", 0)
	step := orchestrator.StepBack
	assert.Negative(t, compareWork(step, step, old, young))
	assert.Negative(t, compareWork(step, step, high, old))
	assert.Positive(t, compareWork(orchestrator.StepStart, step, high, old), "the step decides first")
}

// One session for tasks allows two open pull requests; at two no new task starts.
func TestHandWork_TheLimit(t *testing.T) {
	for name, c := range map[string]struct {
		pulls    int
		err      error
		priority string
		step     orchestrator.Step
		starts   bool
	}{
		"below":              {pulls: 1, priority: taskmodel.PriorityMedium, starts: true},
		"at it":              {pulls: 2, priority: taskmodel.PriorityMedium},
		"over it":            {pulls: 3, priority: taskmodel.PriorityMedium},
		"not counted":        {err: errStore, priority: taskmodel.PriorityMedium},
		"critical":           {pulls: 2, priority: taskmodel.PriorityCritical, starts: true},
		"a text":             {pulls: 2, priority: taskmodel.PriorityMedium, step: orchestrator.StepText, starts: true},
		"a back with a pull": {pulls: 2, priority: taskmodel.PriorityMedium, step: orchestrator.StepOpenPR, starts: true},
		"pull without an ok": {pulls: 2, priority: taskmodel.PriorityMedium, step: orchestrator.StepStart},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			k := r.startable("DEMO-90", c.priority)
			r.steps[k.ID], r.pulls, r.pullsErr = c.step, c.pulls, c.err
			if c.step == orchestrator.StepText {
				r.give = func(_ context.Context, h *orchestrator.HandOut) error {
					reading := bson.NewObjectID()
					h.Settle = &reading
					return nil
				}
			}
			r.sees("one")
			if c.pulls > 0 || c.err != nil {
				r.sees("one") // the look for approved work reads them too
			}
			if c.starts {
				r.gives("one", k)
			}
			next := r.look()
			assert.Equal(t, c.starts, len(r.given) == 1)
			if !c.starts {
				r.soon(next, time.Minute)
			}
		})
	}
}

// The run is told of the limit while something may be a start: listed, to move or not read.
func TestHeldAtLimit(t *testing.T) {
	r := newHand(t, "one")
	waiting := []orchestrator.Unassigned{{TaskKey: "DEMO-90", Priority: taskmodel.PriorityLow, Step: orchestrator.StepStart}}
	critical := []orchestrator.Unassigned{{TaskKey: "DEMO-91", Priority: taskmodel.PriorityCritical}, {TaskKey: "DEMO-92", Step: orchestrator.StepOpenPR}}
	held := func(mv orchestrator.Moves) string { return r.svc.heldAtLimit(t.Context(), r.set, &mv) }
	r.pulls = 2
	const at = "at the limit of open pull requests: 2"
	assert.Equal(t, at, held(orchestrator.Moves{Nobody: waiting, NobodyRead: true}))
	assert.Equal(t, at, held(orchestrator.Moves{Tasks: []orchestrator.Handed{{TaskKey: "DEMO-93"}}, NobodyRead: true}), "only a move")
	assert.Equal(t, at, held(orchestrator.Moves{}), "the list was not read")
	assert.Equal(t, at, held(orchestrator.Moves{Unread: true, NobodyRead: true}), "the moves were not read")
	assert.Empty(t, held(orchestrator.Moves{Nobody: critical, NobodyRead: true}))
	r.pulls = 1
	assert.Empty(t, held(orchestrator.Moves{Nobody: waiting, NobodyRead: true}))
	r.pullsErr = errStore
	assert.Contains(t, held(orchestrator.Moves{Nobody: waiting, NobodyRead: true}), "not counted")
}

// The two passes of a look read the work once.
func TestHandWork_OneReadingForBothPasses(t *testing.T) {
	r := newHand(t, "one")
	k := r.startable("DEMO-90", taskmodel.PriorityMedium)
	r.pulls = 1
	r.sees("one")
	r.sees("one")
	r.gives("one", k)
	r.look()
	assert.Equal(t, []string{"one:DEMO-90"}, r.takers())
	assert.Equal(t, 1, r.scans)
}
