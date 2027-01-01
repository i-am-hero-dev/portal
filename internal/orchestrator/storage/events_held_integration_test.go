//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// heldOff stores a task whose hold of some hours ended now.
func (r *handRig) heldOff(key, status string, over taskmodel.HeldChange, change func(*taskmodel.Task)) *taskmodel.Task {
	over.At = r.now
	return r.put(key, status, "", func(k *taskmodel.Task) {
		k.HeldLog = []taskmodel.HeldChange{{At: over.At.Add(-3 * time.Hour)}, over}
		k.LastStatusChangeAt = &over.At
		if change != nil {
			change(k)
		}
	})
}

// heldEvents returns the events of the minute around the end of the hold, as "kind key".
func (r *handRig) heldEvents() []string {
	r.t.Helper()
	return r.between(r.now.Add(-time.Minute), r.now.Add(time.Minute))
}

// The owner may lift the hold of an open dependency: the task can be started then.
func TestWake_ALiftedDependencyDoesNotBlock(t *testing.T) {
	for _, lifted := range []bool{true, false} {
		r := newHand(t)
		dep := r.put("DEMO-9", taskmodel.StatusHold, "", nil)
		r.heldOff("DEMO-2", taskmodel.StatusTodo, taskmodel.HeldChange{Lifted: true}, func(k *taskmodel.Task) {
			k.DependsOn = []bson.ObjectID{dep.ID}
			if lifted {
				k.HeldPassed = []string{(&taskmodel.HeldReason{Kind: taskmodel.HeldTask, TaskID: dep.ID}).ID()}
			}
		})
		if !lifted {
			assert.Empty(t, r.heldEvents(), "still blocked")
			continue
		}
		assert.Equal(t, []string{"ready DEMO-2"}, r.heldEvents())
	}
}

func TestWake_AHoldEndedAndNobodyHasTheTask(t *testing.T) {
	lifted, ended := taskmodel.HeldChange{Lifted: true}, taskmodel.HeldChange{Ended: true}
	for name, tc := range map[string]struct {
		status string
		over   taskmodel.HeldChange
	}{
		"lifted, in progress": {taskmodel.StatusInProgress, lifted},
		"ended, in progress":  {taskmodel.StatusInProgress, ended},
		"lifted, to do":       {taskmodel.StatusTodo, lifted},
		"ended, to do":        {taskmodel.StatusTodo, ended},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			before := r.put("DEMO-9", taskmodel.StatusDone, "", nil) // closed long ago, no reason to be silent
			r.heldOff("DEMO-2", tc.status, tc.over, func(k *taskmodel.Task) { k.DependsOn = []bson.ObjectID{before.ID} })
			events := r.pullsAll(r.now.Add(-time.Minute), r.now.Add(time.Minute))
			require.Len(t, events, 1)
			assert.Equal(t, "DEMO-2", events[0].TaskKey)
			assert.Equal(t, "ready", string(events[0].Kind))
			assert.True(t, events[0].Unheld)
		})
	}
}

// The hold ended, and there is nobody to find.
func TestWake_AHoldEndedAndTheTaskNeedsNobody(t *testing.T) {
	r := newHand(t)
	lifted, now := taskmodel.HeldChange{Lifted: true}, r.now
	soon := now.Add(5 * time.Hour)
	in := func(key string, change func(*taskmodel.Task)) *taskmodel.Task {
		return r.heldOff(key, taskmodel.StatusInProgress, lifted, change)
	}
	in("DEMO-20", func(k *taskmodel.Task) { k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: soon} })
	in("DEMO-21", func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1", AssignedAt: now, ExpiresAt: soon}
	})
	in("DEMO-22", func(k *taskmodel.Task) {
		k.Status, k.HeldFrom = taskmodel.StatusHold, taskmodel.StatusInProgress
		k.HeldLog = append(k.HeldLog, taskmodel.HeldChange{At: now.Add(time.Second)})
	})
	in("DEMO-23", func(k *taskmodel.Task) { k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: now.Add(-time.Hour)}} })
	parent := in("DEMO-24", nil)
	r.put("DEMO-25", taskmodel.StatusSomeday, "", nil)
	r.put("DEMO-26", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		k.ParentTaskID, k.Claim = &parent.ID, &taskmodel.Claim{ActorID: "bob", ExpiresAt: soon}
	})
	in("DEMO-27", func(k *taskmodel.Task) { k.DependsOn = []bson.ObjectID{parent.ID} })
	run := in("DEMO-28", nil)
	r.insert("agent_runs", &runnermodel.Run{ID: bson.NewObjectID(), TenantID: r.tenant, TaskID: run.ID, TaskKey: run.Key, State: runnermodel.RunRunning, Live: true})
	in("DEMO-29", func(k *taskmodel.Task) { k.DeferUntil = &soon })
	r.heldOff("DEMO-30", taskmodel.StatusReview, lifted, func(k *taskmodel.Task) {
		k.ReviewHold = &taskmodel.ReviewHold{SessionID: "r1", ExpiresAt: soon}
	})
	r.heldOff("DEMO-31", taskmodel.StatusDone, lifted, nil)
	assert.Empty(t, r.heldEvents())
}

// The assignment ran out during the hold: that is an event, and that the task can be started.
func TestWake_AnAssignmentRanOutDuringTheHold(t *testing.T) {
	r := newHand(t)
	r.heldOff("DEMO-2", taskmodel.StatusInProgress, taskmodel.HeldChange{Ended: true}, func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1", AssignedAt: r.now.Add(-4 * time.Hour), ExpiresAt: r.now.Add(-time.Hour)}
	})
	assert.ElementsMatch(t, []string{"untaken DEMO-2", "ready DEMO-2"}, r.heldEvents())
}

// Somebody reads the text of the task: its answer is the event, and not the end of the hold.
func TestWake_AHoldEndedWhileTheTextIsRead(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(r *taskmodel.Reading, now time.Time)
		told   bool
	}{
		"it is read":        {func(*taskmodel.Reading, time.Time) {}, false},
		"it was read":       {func(r *taskmodel.Reading, now time.Time) { at := now.Add(-time.Hour); r.AnsweredAt = &at }, true},
		"nobody reads it":   {func(r *taskmodel.Reading, _ time.Time) { r.Ended = "no reader" }, true},
		"no answer in time": {func(r *taskmodel.Reading, now time.Time) { r.ExpiresAt = now.Add(-time.Hour) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			reading := &taskmodel.Reading{ID: bson.NewObjectID(), StartedAt: r.now.Add(-2 * time.Hour), ExpiresAt: r.now.Add(time.Hour)}
			tc.change(reading, r.now)
			k := r.heldOff("DEMO-2", taskmodel.StatusTodo, taskmodel.HeldChange{Lifted: true}, func(k *taskmodel.Task) { k.Reading = reading })
			if tc.told {
				assert.Contains(t, r.heldEvents(), "ready DEMO-2")
				return
			}
			assert.Empty(t, r.heldEvents())
			answered := r.now.Add(2 * time.Minute)
			r.change(k, bson.M{"reading.answeredAt": answered, "reading.outcome": taskmodel.ReadingReady})
			events := r.pullsAll(r.now.Add(-time.Minute), answered.Add(time.Minute))
			var read []string
			for _, e := range events {
				if string(e.Kind) == "read" {
					read = append(read, e.TaskKey+" "+e.Detail)
				}
			}
			assert.Equal(t, []string{"DEMO-2 " + taskmodel.ReadingReady}, read)
		})
	}
}
