package automerge

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The same head can be asked into two branches.
func TestNewRun_AnotherPullRequestHasTheHead(t *testing.T) {
	run := func(prs ...PRNumber) WorkflowRun {
		return WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "success", PullRequests: prs}
	}
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a")
	w.addCheck(300, "build", "completed", "success", "")
	w.gh.repo.runs[300] = run(PRNumber{Number: 8})
	assert.Equal(t, rerunPutWait, w.run(t).Reason, "ours has its own second run")
	assert.Equal(t, rerunWait, w.run(t).Reason)
	w.onceByLabel(t, "")

	w, _ = cutCIWorld(t)
	w.gh.repo.runs[1] = run(PRNumber{Number: 8})
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.nothingStarted(t, "")
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "of another pull request with the same head")
}

// A run that may be the second one counts as it for the start of another, and as none for
// the verdict.
func TestNewRun_ItsPullRequestIsNotKnown(t *testing.T) {
	for name, prs := range map[string][]PRNumber{"both": {{Number: 7}, {Number: 8}}, "none": {}} {
		maybe := WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "queued", PullRequests: prs}
		for _, suite := range []int64{1, 150} { // the one that was cut off, or one by a person
			w, _ := cutCIWorld(t)
			w.gh.repo.runs[suite] = maybe
			assert.Equal(t, Result{Action: ActionWait, Reason: logWait}, w.run(t), name)
			w.in.LastTry = true
			assert.Equal(t, ActionBlock, w.run(t).Action, name)
			w.nothingStarted(t, name)
			require.Len(t, w.tasks.blockers, 1, name)
			assert.Contains(t, w.tasks.blockers[0], "of this pull request alone", name)
		}
		for at, set := range map[string]func(w *world, do func()){
			"before the label goes": func(w *world, do func()) { w.act.Reviews = &pushingReviews{then: do} },
			"while it is off":       func(w *world, do func()) { w.gh.repo.unlabelling = do },
		} {
			w, _ := cutCIWorld(t)
			set(w, func() { w.gh.repo.runs[150] = maybe })
			assert.Equal(t, Result{Action: ActionWait, Reason: ciLookWait}, w.run(t), "%s, %s", name, at)
			w.nothingStarted(t, name)
			assert.Empty(t, w.recs.rec.Reruns, "%s, %s: the try is taken back", name, at)
		}
	}
}

// GitHub shows a job that hit its own limit as cancelled.
func TestNewRun_ACancelledOneIsNotReplacedByAnotherWorkflow(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*world)
		want   Action
	}{
		"the runs are known": {func(*world) {}, ActionWait}, // for its second run
		"another event": {func(w *world) {
			w.gh.repo.runs[300] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "workflow_dispatch", Status: "completed", Conclusion: "success"}
		}, ActionWait},
		"they cannot be read":     {func(w *world) { w.gh.repo.runsErr = errors.New("502") }, ActionWait},
		"they may not be read":    {func(w *world) { w.gh.repo.runsErr = ErrNoLog }, ActionBlock},
		"its run is not listed":   {func(w *world) { w.gh.repo.unlisted = 1 }, ActionWait},
		"the new one is unlisted": {func(w *world) { delete(w.gh.repo.runs, 300); w.gh.repo.unlisted = 300 }, ActionWait},
	} {
		w, _ := cutCIWorld(t)
		first := w.job(100, "build", "cancelled", "")
		first.Suite = 1
		w.gh.repo.checks[1] = first
		w.addCheck(300, "build", "completed", "success", "")
		w.gh.repo.checks[2].StartedAt = first.CompletedAt
		w.otherWorkflow(300)
		tc.change(w)
		assert.Equal(t, tc.want, w.run(t).Action, name)
		assert.Empty(t, w.gh.repo.merges, name)
		assert.Empty(t, w.gh.repo.reran, name)
	}
}

// build needs e2e: when that one is cut off, GitHub skips build or does not list it.
func TestNewRun_AJobThatTheCheckNeedsWasCutOff(t *testing.T) {
	cut := func(w *world, suite int64, skipped bool) {
		w.addCheck(suite, "e2e", "completed", "failure", limitLog)
		w.gh.repo.runs[suite] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "failure"}
		if skipped {
			w.addCheck(suite, "build", "completed", "skipped", "")
		}
	}
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a", "-a")
	w.gh.repo.checks = w.gh.repo.checks[:1]
	cut(w, 1, true)
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	assert.Equal(t, rerunWait, w.run(t).Reason)
	w.onceByLabel(t, "a new run, no job")
	cut(w, 200, true)
	assert.Equal(t, ActionBlock, w.run(t).Action, "the second one was cut off too")
	w.onceByLabel(t, "")

	for name, change := range map[string]func(*world){
		"build is not listed":  func(*world) {},
		"and the label is off": func(w *world) { w.gh.repo.pr.Labels = nil },
		"another workflow has a green one": func(w *world) {
			w.addCheck(300, "build", "completed", "success", "")
			w.otherWorkflow(300)
		},
	} {
		w, _ = cutCIWorld(t)
		w.reserves("+a", "-a")
		w.gh.repo.checks = w.gh.repo.checks[:1]
		cut(w, 1, false)
		change(w)
		assert.Equal(t, rerunPutWait, w.run(t).Reason, name)
		assert.Equal(t, rerunWait, w.run(t).Reason, name)
		w.onceByLabel(t, name)
		assert.Empty(t, w.gh.repo.merges, name)
	}
}

// Before the label is put on, the checks of other workflows run again as jobs.
func TestNewRun_AnotherWorkflowBeforeTheLabel(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.pr.Labels = nil
	w.gh.repo.checks = w.gh.repo.checks[:1]
	w.addCheck(300, "docs", "completed", "failure", limitLog)
	w.otherWorkflow(300)
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	assert.Equal(t, []int64{w.gh.repo.checks[1].ID}, w.gh.repo.reran)
	assert.Empty(t, w.gh.repo.labelled)
}
