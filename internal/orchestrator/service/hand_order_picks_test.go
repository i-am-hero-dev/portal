package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// The step decides before the priority: approved, a back with a pull request, a back without.
func TestHandWork_ThreePicksByStep(t *testing.T) {
	r := newHand(t, "one", "two", "three")
	bare := r.back("DEMO-81", taskmodel.PriorityHigh, "")
	open := r.back("DEMO-82", taskmodel.PriorityMedium, "")
	approved := r.startable("DEMO-91", taskmodel.PriorityLow)
	r.steps[open.Task.ID], r.steps[approved.ID], r.pulls = orchestrator.StepOpenPR, orchestrator.StepApproved, 2
	r.sees("one", "two", "three")
	r.gives("one", approved)
	r.sees("two", "three")
	r.gives("two", open.Task)
	r.gives("three", bare.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-91", "two:DEMO-82", "three:DEMO-81"}, r.takers())
}

// Of two backs of one step and priority the older task goes first, not the older verdict.
func TestHandBacks_TheOlderTask(t *testing.T) {
	r := newHand(t, "one")
	r.back("DEMO-81", taskmodel.PriorityLow, "")
	older := r.back("DEMO-82", taskmodel.PriorityLow, "")
	older.Task.CreatedAt = older.Task.CreatedAt.Add(-1e12)
	r.sees("one")
	r.gives("one", older.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-82"}, r.takers())
}

// At the limit a critical task goes before approved work, and a returned text before a new one.
func TestHandWork_AgainstTheLimit(t *testing.T) {
	r := newHand(t, "one")
	approved := r.startable("DEMO-91", taskmodel.PriorityMedium)
	critical := r.startable("DEMO-92", taskmodel.PriorityCritical)
	r.steps[approved.ID], r.pulls, r.critical = orchestrator.StepApproved, 12, true
	r.sees("one")
	r.sees("one")
	r.gives("one", critical)
	r.look()
	assert.Equal(t, []string{"one:DEMO-92"}, r.takers())

	for _, pulls := range []int{0, 2} {
		r = newHand(t, "one")
		r.startable("DEMO-90", taskmodel.PriorityHigh)
		text := r.startable("DEMO-93", taskmodel.PriorityLow)
		r.steps[text.ID], r.pulls = orchestrator.StepText, pulls
		r.give = func(_ context.Context, h *orchestrator.HandOut) error {
			reading := bson.NewObjectID()
			h.Settle = &reading
			return nil
		}
		r.sees("one")
		if pulls > 0 {
			r.sees("one")
		}
		r.gives("one", text)
		r.look()
		assert.Equal(t, []string{"one:DEMO-93"}, r.takers(), pulls)
	}
}

// A count that fails does not let a back take the session before the approved work.
func TestHandWork_ApprovedFirstWhileUncounted(t *testing.T) {
	r := newHand(t, "one")
	r.back("DEMO-81", taskmodel.PriorityHigh, "")
	approved := r.startable("DEMO-91", taskmodel.PriorityLow)
	r.steps[approved.ID], r.pullsErr = orchestrator.StepApproved, errStore
	r.sees("one")
	r.gives("one", approved)
	r.sees()
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-91"}, r.takers())
}

// The sessions for tasks count, the ones that only review do not.
func TestPullLimit(t *testing.T) {
	r := newHand(t, "1", "2", "3", "4", "5", "6")
	r.set.Reviewers = []string{"codex"}
	assert.Equal(t, 12, pullLimit(r.set))
}
