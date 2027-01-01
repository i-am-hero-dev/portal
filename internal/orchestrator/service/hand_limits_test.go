package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A session that gave work back is passed over, and another free one gets the task.
func TestHandWork_APausedSessionGetsNothing(t *testing.T) {
	r := newHand(t, "one", "two")
	k := r.startable("DEMO-90", taskmodel.PriorityMedium)
	r.paused["one"] = true
	r.sees("one", "two")
	r.gives("two", k)
	r.look()
	assert.Equal(t, []string{"two:DEMO-90"}, r.takers())
}

func TestHandWork_RefusedDuringTheLook(t *testing.T) {
	r := newHand(t, "one")
	r.startable("DEMO-90", taskmodel.PriorityMedium)
	r.sees("one")
	r.mayStart = func(*taskmodel.Task) error {
		r.paused["one"] = true // after the free sessions were read
		return nil
	}
	r.fits("one", bson.ObjectID{}) // still free, and the pause is asked last
	r.look()
	assert.Empty(t, r.given)
}

func TestHandWork_TheSettingIsOff(t *testing.T) {
	r := newHand(t, "one")
	r.set.HandOut = model.HandOutOff
	r.startable("DEMO-90", taskmodel.PriorityHigh)
	r.look()
	assert.Empty(t, r.given)
}

func TestHandWork_OnlyTheGoalsSubtree(t *testing.T) {
	r := newHand(t, "one")
	r.set.HandOut = model.HandOutGoal
	r.startable("DEMO-90", taskmodel.PriorityHigh)
	in := r.startable("DEMO-91", taskmodel.PriorityLow)
	r.goal = map[bson.ObjectID]bool{in.ID: true}
	r.sees("one")
	r.gives("one", in)
	r.look()
	assert.Equal(t, []string{"one:DEMO-91"}, r.takers())
}

// A critical task that the setting keeps back does not count as an open critical step.
func TestHandWork_ACriticalOutsideTheGoal(t *testing.T) {
	r := newHand(t, "one")
	r.set.HandOut = model.HandOutGoal
	in, out := r.task("DEMO-91", taskmodel.PriorityCritical), r.task("DEMO-90", taskmodel.PriorityCritical)
	r.goal = map[bson.ObjectID]bool{in.ID: true}
	r.work = []taskmodel.Task{*in, *out}
	may := r.svc.startable(r.set, &scan{})
	assert.NoError(t, may(context.Background(), r.task("DEMO-92", taskmodel.PriorityCritical)), "a back")
	assert.NoError(t, may(context.Background(), in))
	assert.Error(t, may(context.Background(), out))
}

// The critical check and the hand-out of one look share one read of what can be started.
func TestHandWork_OneReadOfWhatCanStart(t *testing.T) {
	r := newHand(t, "one")
	r.set.HandOut = model.HandOutGoal
	a, b := r.startable("DEMO-90", taskmodel.PriorityCritical), r.startable("DEMO-91", taskmodel.PriorityCritical)
	in := r.startable("DEMO-92", taskmodel.PriorityCritical)
	r.goal, r.asked = map[bson.ObjectID]bool{in.ID: true}, []*taskmodel.Task{a, b}
	r.sees("one")
	r.gives("one", in)
	r.look()
	assert.Equal(t, []string{"one:DEMO-92"}, r.takers())
	assert.Equal(t, 1, r.scans)
}

func TestHandWork_ALostMessageOutsideTheSetting(t *testing.T) {
	for _, setting := range []string{model.HandOutOff, model.HandOutGoal} {
		r := newHand(t, "one")
		r.set.HandOut = setting
		r.lost("DEMO-90", taskmodel.PriorityMedium, "one")
		if setting == model.HandOutGoal {
			r.sees() // nobody is free: only the lost message is at stake
		}
		r.look()
		assert.Empty(t, r.sent, setting)
	}
}

// The task is in the goal when the look reads it, and then it or one above it is moved away.
func TestHandWork_MovedOutOfTheGoalDuringTheLook(t *testing.T) {
	for name, beforeTheWrite := range map[string]bool{"before the assignment": true, "before the message": false} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			r.set.HandOut = model.HandOutGoal
			k := r.startable("DEMO-91", taskmodel.PriorityLow)
			r.goal = map[bson.ObjectID]bool{k.ID: true}
			r.sees("one")
			if beforeTheWrite {
				r.mayStart = func(*taskmodel.Task) error { r.goal = nil; return nil }
			} else {
				r.fits("one", bson.ObjectID{})
				r.between = func(string) { r.goal = nil }
			}
			r.look()
			assert.Empty(t, r.given)
		})
	}
}

// The whole goal is read once per look; each check of one task reads only its way up.
func TestHandWork_GoalChecksReadOneTaskEach(t *testing.T) {
	r := newHand(t, "one", "two", "three")
	r.set.HandOut = model.HandOutGoal
	a, b := r.startable("DEMO-91", taskmodel.PriorityHigh), r.startable("DEMO-92", taskmodel.PriorityLow)
	r.startable("DEMO-93", taskmodel.PriorityLow)
	r.goal = map[bson.ObjectID]bool{a.ID: true, b.ID: true}
	r.sees("one", "two", "three")
	r.able("one", "one")
	r.freeBut("one", bson.ObjectID{}) // kept for this look, and busy by then
	r.gives("two", a)
	r.gives("three", b)
	r.look()
	assert.Equal(t, []string{"two:DEMO-91", "three:DEMO-92"}, r.takers())
	assert.Equal(t, 1, r.trees)
	assert.Equal(t, []string{"one", "two", "three"}, r.reserved)
	assert.Equal(t, []bson.ObjectID{a.ID, a.ID, a.ID, b.ID, b.ID}, r.walks, "the busy one, then before and after each write")
}
