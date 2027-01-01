package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A task taken out of review and then put to todo, as nobody held it, is still one that
// the merge of its pull request hands over.
func TestComesBack_NobodyHeldItMeanwhile(t *testing.T) {
	out := taskmodel.StatusChange{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: deliverymodel.AutoMergeActor, MovedFor: "red"}
	unheld := taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusTodo, Reason: taskmodel.NobodyHoldsIt}
	released := taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusTodo}
	two := &deliverymodel.Delivery{PRs: []deliverymodel.PR{
		{Repo: "acme/app", Number: 1, State: deliverymodel.PROpen}, {Repo: "acme/app", Number: 2, State: deliverymodel.PROpen},
	}}
	in := Input{Repo: "acme/app", PR: 1}
	of := func(h ...taskmodel.StatusChange) *taskmodel.Task {
		return &taskmodel.Task{Status: h[len(h)-1].To, StatusHistory: h}
	}

	assert.True(t, comesBack(of(out, unheld), &deliverymodel.Delivery{}, in))
	assert.True(t, comesBack(of(out, unheld), two, in), "the merge took it out")
	assert.False(t, comesBack(of(out, released), &deliverymodel.Delivery{}, in), "somebody put it to todo")
}
