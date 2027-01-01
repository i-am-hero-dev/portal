package automerge

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

// leaveOut drops the second run and its check from what GitHub lists; the red one stays.
func (w *world) leaveOut() { w.gh.repo.checks = w.gh.repo.checks[:2:2] }

func TestBuild_TheRunLeavesTheList(t *testing.T) {
	w := redBuild(t)
	now := w.clock()
	w.askBuild(t)
	w.run(t)
	w.newRun(2, "in_progress", "", "")
	w.run(t)
	w.leaveOut()
	*now = now.Add(model.CIStartGrace + time.Minute)

	res := w.run(t)

	assert.Equal(t, ActionWait, res.Action)
	assert.Empty(t, w.tasks.moves, "the old red sends nothing back")
	assert.Equal(t, model.BuildRunning, w.built().State, "the attempt is kept")

	w.newRun(2, "completed", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, "success", w.built().Result)
}

// Long after the label, so that a head without a build would get it again.
func TestBuild_ASeenRunIsNotListed(t *testing.T) {
	for name, tc := range map[string]struct {
		status, conclusion string
		after              time.Duration
		action             Action
	}{
		"ended green":         {"completed", "success", 30 * time.Minute, ActionWait},
		"ended red":           {"completed", "failure", 30 * time.Minute, ActionWait},
		"running for 2 hours": {"in_progress", "", 3 * time.Hour, ActionBlock},
	} {
		w := redBuild(t)
		now := w.clock()
		w.askBuild(t)
		w.run(t)
		w.newRun(2, tc.status, tc.conclusion, "boom")
		w.gh.repo.mergeErr = ErrMergeRefused // so that the head is looked at again
		w.run(t)
		w.leaveOut()
		w.gh.repo.checks = w.gh.repo.checks[:2]
		*now = now.Add(tc.after)

		res := w.run(t)

		assert.Equal(t, tc.action, res.Action, name)
		assert.Contains(t, res.Reason, buildUnlistedWait, name)
		assert.Len(t, w.gh.repo.labelled, 1, "%s: no label for it", name)
	}
}

// GitHub starts no check on a conflict, so no build is waited for then.
func TestBuild_AConflictComesBeforeTheWait(t *testing.T) {
	for name, status := range map[string]string{"the run ended": "completed", "the run goes on": "in_progress", "no run yet": ""} {
		w := redBuild(t)
		w.askBuild(t)
		w.run(t)
		if status != "" {
			conclusion := map[string]string{"completed": "success"}[status]
			w.newRun(2, status, conclusion, "")
			w.gh.repo.mergeErr = ErrMergeRefused // the task stays in review
			w.run(t)
			w.leaveOut()
		}
		w.gh.repo.pr.MergeableState = "dirty"
		w.tasks.moves = nil

		res := w.run(t)

		assert.Equal(t, ActionFail, res.Action, name)
		assert.Contains(t, res.Reason, "conflicts with", name)
		assert.NotEmpty(t, w.tasks.moves, "%s: sent back", name)
	}
}

// The run of a request that was given back comes late: the next request does not take it.
func TestBuild_ALateRunOfAnEarlierLabel(t *testing.T) {
	w := redBuild(t)
	now := w.clock()
	w.askBuild(t)
	w.run(t)
	early := *now
	*now = now.Add(model.CIStartGrace + time.Minute)
	w.run(t)
	w.askBuild(t)
	w.run(t)

	w.gh.repo.runs[2] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "cancelled", CreatedAt: early}
	w.gh.repo.runs[3] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "in_progress", CreatedAt: *now}
	w.run(t)

	assert.Equal(t, model.BuildRunning, w.built().State)
	assert.Equal(t, int64(3), w.built().NewRun)
}

func TestBuild_ASlowLabelIsNotGivenBack(t *testing.T) {
	w := redBuild(t)
	now := w.clock()
	w.askBuild(t)
	w.gh.repo.labelling = func() {
		*now = now.Add(model.CIStartGrace + time.Minute)
		w.run(t)
	}

	w.run(t)

	assert.Equal(t, model.BuildRequested, w.built().State)
}

func TestBuild_TwoByHand(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.run(t)
	w.newRun(2, "completed", "failure", "boom")
	w.run(t)
	w.askBuild(t)
	w.run(t)
	require.Len(t, w.gh.repo.labelled, 2)

	w.newRun(3, "in_progress", "", "")
	assert.Equal(t, buildRunsWait, w.run(t).Reason)
	first, second := w.recs.rec.Builds[0], w.recs.rec.Builds[1]
	assert.Equal(t, []string{model.BuildEnded, "failure"}, []string{first.State, first.Result})
	assert.Equal(t, model.BuildRunning, second.State)

	w.newRun(3, "completed", "failure", "boom")
	w.addCheck(4, "build", "completed", "success", "") // a later run of another
	w.run(t)

	assert.Equal(t, "failure", w.built().Result, "its own run, not the newest")
}

func TestBuild_ARunThatIsNotOurs(t *testing.T) {
	w := redBuild(t)
	w.askBuild(t)
	w.gh.repo.labelDown = ErrLabelRefused
	w.gh.repo.unlabelling = func() {
		w.newRun(2, "in_progress", "", "")
		w.run(t)
	}

	w.run(t)

	assert.Equal(t, model.BuildRefused, w.built().State)
	for _, c := range w.tasks.comments {
		assert.NotContains(t, c, "label is put on", "GitHub refused the label")
	}
}
