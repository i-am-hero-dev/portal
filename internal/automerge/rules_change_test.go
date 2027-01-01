package automerge

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
)

// GitHub may list an earlier run late, and the one that was cut off not at all.
func TestNewRun_AnEarlierRunAppears(t *testing.T) {
	early := func(prs ...PRNumber) func(*world) {
		return func(w *world) {
			w.gh.repo.runs[50] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "failure", PullRequests: append([]PRNumber{}, prs...)}
		}
	}
	for name, change := range map[string]func(*world){
		"ours":                      early(PRNumber{Number: 7}),
		"of nobody":                 early(),
		"of two":                    early(PRNumber{Number: 7}, PRNumber{Number: 8}),
		"the cut-off one goes away": func(w *world) { w.gh.repo.unlisted = 1 },
	} {
		for at, set := range map[string]func(w *world, do func()){
			"before the label goes": func(w *world, do func()) { w.act.Reviews = &pushingReviews{then: do} },
			"while it is off":       func(w *world, do func()) { w.gh.repo.unlabelling = do },
		} {
			w, _ := cutCIWorld(t)
			set(w, func() { change(w) })
			assert.Equal(t, Result{Action: ActionWait, Reason: ciLookWait}, w.run(t), "%s, %s", name, at)
			w.nothingStarted(t, name)
			assert.Empty(t, w.recs.rec.Reruns, "%s, %s: the try is taken back", name, at)
		}
	}
}

const noLabel = "on:\n  pull_request:\n    types: [opened, synchronize]\njobs:\n  e2e: {}\n  build: {}\n"

func TestNewRun_TheTriggerChanged(t *testing.T) {
	change := func(w *world, main, head string) {
		w.gh.repo.files, w.gh.repo.atHead = map[string]string{workflowPath(1): main}, map[string]string{workflowPath(1): head}
	}
	for name, files := range map[string][2]string{
		"main lost the label":             {noLabel, ciFile},
		"the head has it no more either":  {noLabel, noLabel},
		"both files lost it":              {otherFile, otherFile},
		"main lost the label and the job": {otherFile, ciFile},
		"only the head has the job":       {otherFile, namesake},
		"the one of the head is no file":  {otherFile, "on: ["},
	} {
		w, _ := cutCIWorld(t)
		change(w, files[0], files[1])
		assert.Equal(t, ActionBlock, w.run(t).Action, name)
		w.nothingStarted(t, name)
	}

	// The label was put on again before the change.
	for name, main := range map[string]string{"no label": noLabel, "nothing of it": otherFile, "no file": ""} {
		w, now := cutCIWorld(t)
		w.reserves("+a", "-a", "-a", "+b", "-a")
		w.run(t)
		change(w, main, main)
		assert.Equal(t, rerunWait, w.run(t).Reason, name)
		*now = now.Add(model.CIStartGrace)
		assert.Equal(t, ActionBlock, w.run(t).Action, "%s: its run is late", name)
		w.newRun(200, "completed", "success", "")
		assert.Equal(t, ActionMerge, w.run(t).Action, "%s: and is judged when it comes", name)
		w.onceByLabel(t, name)
	}
}

func TestNewRun_TheTriggerChangedAndTheNextRunLacksTheCheck(t *testing.T) {
	for name, skipped := range map[string]bool{"skipped": true, "missing": false} {
		for _, pull := range []int{7, 8} { // the namesake is of another workflow, or pull request
			w, _ := cutCIWorld(t)
			w.reserves("+a", "-a")
			first := w.job(100, "e2e", "cancelled", limitLog)
			first.Suite = 1
			w.gh.repo.checks[1] = first
			require.Equal(t, rerunPutWait, w.run(t).Reason, name)
			w.gh.repo.files = map[string]string{workflowPath(1): otherFile}
			w.addCheck(200, "e2e", "completed", "success", "")
			w.gh.repo.checks[2].StartedAt = first.CompletedAt
			if skipped {
				w.addCheck(200, "build", "completed", "skipped", "")
			}
			w.gh.repo.runs[200] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "success"}
			w.addCheck(300, "build", "completed", "success", "")
			w.otherWorkflow(300)
			if pull == 8 {
				w.gh.repo.runs[300] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "success", PullRequests: []PRNumber{{Number: 8}}}
			}
			assert.Equal(t, ActionBlock, w.run(t).Action, name)
			assert.Empty(t, w.gh.repo.merges, name)
			w.onceByLabel(t, name)
		}
	}
}

func TestNewRun_TheRulesChanged(t *testing.T) {
	for name, ci := range map[string]prpolicy.CI{"no label": {}, "another label": {Label: "test", Check: "build"}} {
		w, now := cutCIWorld(t)
		w.reserves("+a", "-a")
		w.run(t)
		*now = now.Add(model.CIStartGrace)
		w.gh.repo.rules.CI = ci
		assert.Equal(t, ActionBlock, w.run(t).Action, name)
		w.onceByLabel(t, name)
	}

	// No second run yet, but iamhero had put the label on for this head.
	w, _ := cutCIWorld(t)
	first := w.gh.repo.checks
	w.gh.repo.checks, w.gh.repo.pr.Labels = first[:1], nil
	w.run(t)
	require.Equal(t, []string{sha1}, w.gh.repo.labelled)
	w.gh.repo.checks, w.gh.repo.rules.CI = first, prpolicy.CI{}
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Empty(t, w.gh.repo.reran)
}

// The files say nothing of the label any more, but the run does.
func TestNewRun_TheRunPointsToTheLabel(t *testing.T) {
	for name, tc := range map[string]struct {
		build string        // how the job build is listed, "" = not
		began time.Duration // after iamhero put the label on
		job   bool          // it runs again
	}{
		"build was skipped":            {"skipped", -time.Hour, false},
		"it began by the label":        {"", 2 * time.Second, false},
		"GitHub's clock is a bit slow": {"", -2 * time.Second, false},
		"it began at the push":         {"", -time.Hour, true},
	} {
		w, now := cutCIWorld(t)
		w.gh.repo.files = map[string]string{workflowPath(1): otherFile}
		w.asked(&model.CIAsk{Repo: "alice/portal", Number: 7, SHA: sha1, At: *now, Put: true})
		w.gh.repo.checks = w.gh.repo.checks[:1]
		w.addCheck(1, "e2e", "completed", "failure", limitLog)
		if tc.build != "" {
			w.addCheck(1, "build", "completed", tc.build, "")
		}
		w.gh.repo.runs[1] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "failure", CreatedAt: now.Add(tc.began)}
		res := w.run(t)
		assert.Empty(t, w.gh.repo.labelled, name)
		assert.Equal(t, tc.job, len(w.gh.repo.reran) == 1, name)
		assert.Equal(t, tc.job, res.Action == ActionWait, name)
		assert.Empty(t, w.gh.repo.merges, name)
	}
}
