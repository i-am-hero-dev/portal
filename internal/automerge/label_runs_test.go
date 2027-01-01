package automerge

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

func TestNewRun_APersonWasFirst(t *testing.T) {
	for name, tc := range map[string]struct {
		conclusion, log string
		want            Action
	}{
		"green":            {"success", "", ActionMerge},
		"a test failed":    {"failure", failedLog, ActionFail},
		"cut off as well":  {"failure", limitLog, ActionBlock},
		"cancelled by now": {"cancelled", "", ActionBlock},
	} {
		w, now := cutCIWorld(t)
		w.newRun(150, "in_progress", "", "")
		assert.Equal(t, ActionWait, w.run(t).Action, name)
		w.newRun(150, "completed", tc.conclusion, tc.log)
		*now = now.Add(model.CIAskAgain)
		assert.Equal(t, tc.want, w.run(t).Action, name)
		w.nothingStarted(t, name)
	}
}

// After the blocker a person starts a third run by hand: it is judged.
func TestNewRun_AThirdRunByHandCounts(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a", "+b", "-a")
	w.run(t)
	w.newRun(200, "completed", "failure", limitLog)
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.addCheck(300, "build", "completed", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	w.onceByLabel(t, "")
}

// A failed test in the older run is a fault of the code, whatever came after.
func TestNewRun_AFailedTestStays(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.logs[100] = failedLog
	w.newRun(150, "completed", "success", "")
	assert.Equal(t, ActionFail, w.run(t).Action)
}

func TestNewRun_ThePersonRanTheJobAgain(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.runs[1] = WorkflowRun{Workflow: 1, Attempt: 2, Event: "pull_request", Status: "completed", Conclusion: "failure"}
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.nothingStarted(t, "")
	assert.Len(t, w.tasks.blockers, 1)
}

// The file of a workflow says whether the label starts it, not the name of a check.
func TestNewRun_AnotherWorkflowHasTheSameName(t *testing.T) {
	for name, tc := range map[string]struct {
		conclusion, log, other, otherLog string
		label                            bool // it is put on once more
	}{
		"ci was cut off":          {"failure", limitLog, "success", "", true},
		"the other one was":       {"success", "", "failure", limitLog, false},
		"both":                    {"failure", limitLog, "failure", limitLog, false},
		"and the other one waits": {"failure", limitLog, "", "", false},
	} {
		for _, both := range []bool{false, true} { // does the label start both
			w, _ := cutCIWorld(t)
			w.gh.repo.checks = w.gh.repo.checks[:1]
			if both || tc.other != "" {
				w.reserves("+a", "-a")
			}
			w.addCheck(1, "build", "completed", tc.conclusion, tc.log)
			status := "completed"
			if tc.other == "" {
				status = "queued"
			}
			w.addCheck(300, "build", status, tc.other, tc.otherLog)
			w.otherWorkflow(300)
			w.gh.repo.files = map[string]string{workflowPath(2): namesake}
			if both {
				w.gh.repo.files = map[string]string{workflowPath(2): ciFile}
			}
			res := w.run(t)
			w.run(t)
			assert.Empty(t, w.gh.repo.merges, name)
			if both {
				w.nothingStarted(t, name)
				if status == "completed" {
					assert.Equal(t, ActionBlock, res.Action, name)
					require.Len(t, w.tasks.blockers, 1, name)
					assert.Contains(t, w.tasks.blockers[0], "several workflows with a check build", name)
				}
				continue
			}
			assert.Equal(t, tc.label, len(w.gh.repo.labelled) == 1, name)
			assert.Empty(t, w.gh.repo.reran, "%s: it has the check of the label", name)
		}
	}
}

// The other one came after the label was put on, for ci: that is recorded.
func TestNewRun_AnotherWorkflowComesLater(t *testing.T) {
	for name, at := range map[string]func(w *world, other func()){
		"while the label is off": func(w *world, other func()) { w.gh.repo.unlabelling = other },
		"after a lost answer":    func(w *world, _ func()) { w.gh.repo.labelFail = errors.New("no answer") },
	} {
		w, now := cutCIWorld(t)
		if name == "while the label is off" {
			w.reserves("+a", "-a", "-a", "+b", "-a")
		}
		other := func() {
			w.addCheck(300, "build", "completed", "success", "")
			w.otherWorkflow(300)
		}
		at(w, other)
		assert.Equal(t, rerunPutWait, w.run(t).Reason, name)
		if len(w.gh.repo.checks) == 2 {
			other()
		}
		assert.Equal(t, rerunWait, w.run(t).Reason, name)
		*now = now.Add(model.CIStartGrace)
		assert.Equal(t, ActionBlock, w.run(t).Action, "%s: ci has no run yet", name)
		assert.Empty(t, w.gh.repo.merges, name)
		w.addCheck(400, "build", "completed", "success", "")
		assert.Equal(t, ActionMerge, w.run(t).Action, name)
		w.onceByLabel(t, name)
	}
}

func TestNewRun_ItsRunIsNotListedYet(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.unlisted = 1
	assert.Equal(t, Result{Action: ActionWait, Reason: logWait}, w.run(t))
	w.in.LastTry = true
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.nothingStarted(t, "no job on the old merge")
	w.in.LastTry, w.gh.repo.unlisted = false, 0
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	w.onceByLabel(t, "")
}

// The workflow file cannot be used, or the run was cancelled before it had a job.
func TestNewRun_ItHasNoJobsAndAnotherWorkflowIsGreen(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a")
	w.run(t)
	w.addCheck(300, "build", "completed", "success", "")
	w.otherWorkflow(300)
	w.gh.repo.runs[400] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "startup_failure"}
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Contains(t, res.Reason, "has no check build")
	assert.Empty(t, w.gh.repo.merges)
}

// A run by hand tests the head and not the merge: it is no second one and hinders none.
func TestNewRun_ARunByHandOfTheWorkflow(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a")
	w.addCheck(300, "build", "completed", "success", "")
	w.gh.repo.runs[300] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "workflow_dispatch", Status: "completed", Conclusion: "success"}
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	assert.Equal(t, rerunWait, w.run(t).Reason)
	w.onceByLabel(t, "")
}

// Two jobs were cut off, and a person has one of them run again.
func TestNewRun_AnotherJobRunsAgain(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.runs[1] = WorkflowRun{Workflow: 1, Attempt: 2, Event: "pull_request", Status: "in_progress"}
	assert.Equal(t, Result{Action: ActionWait, Reason: nextRunWait}, w.run(t))
	assert.Empty(t, w.tasks.blockers)
	w.nothingStarted(t, "")
}

// The check of the label's name in a run by a push is not the one of the label.
func TestNewRun_OnlyRunsOfThePullRequest(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.runs[1] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "push", Status: "completed", Conclusion: "failure"}
	w.run(t)
	assert.Equal(t, []int64{100}, w.gh.repo.reran)
	assert.Empty(t, w.gh.repo.labelled)
}

func TestNewRun_TwoJobsOfOneRun(t *testing.T) {
	for name, tc := range map[string]struct {
		conclusion, log string
		want            Action
	}{"green": {"success", "", ActionMerge}, "a test failed": {"failure", failedLog, ActionFail}, "cut off": {"failure", limitLog, ActionBlock}} {
		w, _ := cutCIWorld(t)
		w.reserves("+a", "-a", "-a")
		w.addCheck(1, "e2e", "completed", "failure", limitLog)
		assert.Equal(t, rerunPutWait, w.run(t).Reason, name)
		assert.Equal(t, rerunWait, w.run(t).Reason, name)
		w.addCheck(200, "build", "completed", "success", "")
		w.addCheck(200, "e2e", "completed", tc.conclusion, tc.log)
		assert.Equal(t, tc.want, w.run(t).Action, name)
		w.onceByLabel(t, name)
		require.Contains(t, w.tasks.comments[0], "runs once more", name)
	}
}

// Another workflow was cut off too: its job runs again by itself, as before.
func TestNewRun_AnotherWorkflowKeepsItsSecondRun(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a")
	w.addCheck(300, "docs", "completed", "failure", limitLog)
	w.otherWorkflow(300)
	docs := w.gh.repo.checks[2].ID
	w.run(t)
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	assert.Equal(t, []int64{docs}, w.gh.repo.reran)
}

func TestNewRun_ItsChecksAreNotListedYet(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a", "-a")
	w.run(t)
	w.gh.repo.runs[200] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "queued"}
	assert.Equal(t, ActionWait, w.run(t).Action)
	w.gh.repo.runs[200] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "failure"}
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action, "a workflow file that cannot be used has no jobs")
	assert.Contains(t, res.Reason, "has no check build")
	w.onceByLabel(t, "")
}

func TestNewRun_TheRunsCannotBeRead(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.runsErr = errors.New("502")
	assert.Equal(t, Result{Action: ActionWait, Reason: logWait}, w.run(t))
	w.in.LastTry = true
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.nothingStarted(t, "")
	w.noBack(t)
	assert.Len(t, w.tasks.blockers, 1)

	w.gh.repo.logs[100] = failedLog
	assert.Equal(t, ActionFail, w.run(t).Action, "a failed test needs no list of runs")
}
