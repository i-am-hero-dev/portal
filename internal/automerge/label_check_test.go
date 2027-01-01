package automerge

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func inSuite(c Check, suite int64) Check {
	c.Suite = suite
	return c
}

// A check named like the one that the label starts, but of another run, neither stands in
// for that run nor keeps the label from being put on.
func TestStartCI_ABuildOfAnotherWorkflowIsNoCI(t *testing.T) {
	pushRun := WorkflowRun{Workflow: 2, Event: "push", Status: "completed", Conclusion: "success"}
	t.Run("a push run before the label", func(t *testing.T) {
		w := labelWorld(t)
		w.gh.repo.runs = map[int64]WorkflowRun{9: pushRun}
		w.gh.repo.checks = append(w.gh.repo.checks, inSuite(ciCheck("build", "success"), 9))
		assert.Equal(t, Result{Action: ActionWait, Reason: ciPutWait}, w.run(t), "the label is put on")
		assert.Len(t, w.gh.repo.labelled, 1)
		assert.Empty(t, w.gh.repo.merges)
	})
	t.Run("after the label its own build was skipped", func(t *testing.T) {
		w := labelWorld(t)
		w.run(t) // puts the label on
		w.gh.repo.runs = map[int64]WorkflowRun{9: pushRun}
		w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "skipped")), inSuite(ciCheck("build", "success"), 9))
		assert.Equal(t, Result{Action: ActionWait, Reason: ciStartWait}, w.run(t))
		assert.Empty(t, w.gh.repo.merges)
	})
	t.Run("a pull request run of a namesake", func(t *testing.T) {
		w := labelWorld(t)
		w.gh.repo.files = map[string]string{workflowPath(2): namesake}
		w.gh.repo.runs = map[int64]WorkflowRun{9: {Workflow: 2, Event: "pull_request", Status: "completed", Conclusion: "success"}}
		w.gh.repo.checks = append(w.gh.repo.checks, inSuite(ciCheck("build", "success"), 9))
		d := w.run(t)
		assert.Equal(t, ActionBlock, d.Action)
		assert.Contains(t, d.Reason, "give the check of another workflow another name")
		assert.Empty(t, w.gh.repo.labelled, "not put on while it cannot be told")
		assert.Empty(t, w.gh.repo.merges)
	})
	t.Run("another label starts a namesake", func(t *testing.T) {
		w := labelWorld(t)
		w.gh.repo.files = map[string]string{workflowPath(2): ciFile}
		w.gh.repo.runs = map[int64]WorkflowRun{9: {Workflow: 2, Event: "pull_request", Status: "completed", Conclusion: "success"}}
		w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "skipped")), inSuite(ciCheck("build", "success"), 9))
		d := w.run(t)
		assert.Equal(t, ActionBlock, d.Action)
		assert.Contains(t, d.Reason, "labels start several workflows with a check build")
		assert.Empty(t, w.gh.repo.merges)
	})
	t.Run("the check is listed before its run, with no ask recorded", func(t *testing.T) {
		w := labelWorld(t)
		w.gh.repo.pr.Labels = []string{"ci"} // a person put it on
		w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "success")))
		w.gh.repo.unlisted = 5
		assert.Equal(t, Result{Action: ActionWait, Reason: runsWait}, w.run(t))
		assert.Empty(t, w.gh.repo.labelled, "the label is not taken off and put on again over a green run")
		assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels)
		w.gh.repo.unlisted = 0
		assert.Equal(t, ActionMerge, w.run(t).Action, "its own run counts")
	})
	for name, tc := range map[string]struct {
		fail func(w *world)
		last bool
		want string // "" = wait
	}{
		"the runs, for now":                    {fail: func(w *world) { w.gh.repo.runsErr = errors.New("github is down") }},
		"the workflow file, for now":           {fail: func(w *world) { w.gh.repo.fileErr = errors.New("github is down") }},
		"the workflow files, at the last look": {fail: func(w *world) { w.gh.repo.fileErr = errors.New("github is down") }, last: true, want: "the workflow files: github is down"},
		"the runs, at the last look":           {fail: func(w *world) { w.gh.repo.runsErr = errors.New("github is down") }, last: true, want: "cannot be read: github is down"},
		"the runs, without permission":         {fail: func(w *world) { w.gh.repo.runsErr = ErrNoLog }, want: "Give the GitHub App the permission Actions"},
	} {
		t.Run(name, func(t *testing.T) {
			w := labelWorld(t)
			w.run(t)
			w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "success")))
			tc.fail(w)
			w.in.LastTry = tc.last
			d := w.run(t)
			if tc.want == "" {
				assert.Equal(t, Result{Action: ActionWait, Reason: runsWait}, d)
			} else {
				assert.Equal(t, ActionBlock, d.Action)
				assert.Contains(t, d.Reason, tc.want)
			}
			assert.Empty(t, w.gh.repo.merges)
		})
	}
}

// The workflow of another label ran when the pull request was opened. That of the label has
// not, and counts all the same.
func TestStartCI_ANamesakeOfAnotherLabelRanFirst(t *testing.T) {
	const early = "on:\n  pull_request:\n    types: [opened, labeled]\njobs:\n  build: {}\n"
	const computed = "on:\n  pull_request:\n    types: [labeled]\njobs:\n  one:\n    name: ${{ matrix.name }}\n"
	const lines = "|-\n      ${{\n        'build' }}"
	const braces = `"${{ contains('}}', '}') && 'build' || 'test' }}"`
	computedOver := func(name string) string {
		return "on:\n  pull_request:\n    types: [labeled]\njobs:\n  one:\n    name: " + name + "\n"
	}
	for name, files := range map[string]map[string]string{
		"it has a build":                        {workflowPath(2): early},
		"the name of the other one is computed": {workflowPath(1): computed, workflowPath(2): early},
		"computed over lines":                   {workflowPath(1): computedOver(lines), workflowPath(2): early},
		"computed with braces in a string":      {workflowPath(1): computedOver(braces), workflowPath(2): early},
	} {
		w := labelWorld(t)
		w.gh.repo.files = files
		w.gh.repo.runs = map[int64]WorkflowRun{9: {Workflow: 2, Event: "pull_request", Status: "completed", Conclusion: "success"}}
		w.gh.repo.checks = append(w.gh.repo.checks, inSuite(ciCheck("build", "success"), 9))
		d := w.run(t)
		assert.Equal(t, ActionBlock, d.Action, name)
		assert.Contains(t, d.Reason, workflowPath(1)+", "+workflowPath(2), name)
		assert.Empty(t, w.gh.repo.labelled, name)
		assert.Empty(t, w.gh.repo.merges, name)
	}
}

// Whether a label starts a workflow that ran is read at the head too.
func TestStartCI_TheFileAtTheHeadCannotBeRead(t *testing.T) {
	w := labelWorld(t)
	w.gh.repo.runs = map[int64]WorkflowRun{9: {Workflow: 2, Event: "pull_request", Status: "completed", Conclusion: "success"}}
	w.gh.repo.checks = append(w.gh.repo.checks, inSuite(ciCheck("build", "success"), 9))
	w.gh.repo.headErr = errors.New("github is down")
	assert.Equal(t, Result{Action: ActionWait, Reason: runsWait}, w.run(t))
	assert.Empty(t, w.gh.repo.labelled)
	assert.Empty(t, w.gh.repo.merges)
}

// GitHub does not say that the run of the label is of this pull request alone.
func TestStartCI_ARunOfNobody(t *testing.T) {
	for name, prs := range map[string][]PRNumber{"none is named": {}, "two are": {{Number: 7}, {Number: 8}}} {
		w := labelWorld(t)
		w.run(t)
		w.gh.repo.runs = map[int64]WorkflowRun{5: {Workflow: 1, Event: "pull_request", Status: "completed", Conclusion: "success", PullRequests: prs}}
		w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "success")))
		assert.Equal(t, Result{Action: ActionWait, Reason: runsWait}, w.run(t), name)
		w.in.LastTry = true
		d := w.run(t)
		assert.Equal(t, ActionBlock, d.Action, name)
		assert.Contains(t, d.Reason, "of this pull request alone", name)
		assert.Empty(t, w.gh.repo.merges, name)
		assert.Len(t, w.gh.repo.labelled, 1, name)
	}
}

// labelCheck on its own: which of several checks of that name counts.
func TestLabelCheck_WhichCounts(t *testing.T) {
	const otherApp = 4242
	ours := WorkflowRun{ID: 5, Suite: 5, Workflow: 1, Event: eventPullRequest, Path: workflowPath(1), PullRequests: []PRNumber{{Number: 7}}}
	namesake := WorkflowRun{ID: 9, Suite: 9, Workflow: 2, Event: eventPullRequest, Path: workflowPath(2), PullRequests: []PRNumber{{Number: 7}}}
	elsewhere := WorkflowRun{ID: 6, Suite: 6, Workflow: 1, Event: eventPullRequest, Path: workflowPath(1), PullRequests: []PRNumber{{Number: 8}}}
	nobody, both := ours, ours
	nobody.PullRequests, both.PullRequests = nil, []PRNumber{{Number: 7}, {Number: 8}}
	both.ID, both.Suite = 8, 8
	green := ciCheck("build", "success")
	for name, tc := range map[string]struct {
		checks []Check
		starts map[int64]startsWith
		runs   []WorkflowRun
		label  []int64 // the workflows that can be that of the label, 1 when empty
		last   bool
		want   Action // "" = it counts
	}{
		"ours":                                         {checks: []Check{inSuite(green, 5)}, runs: []WorkflowRun{ours}, starts: map[int64]startsWith{1: {by: startsByTheOne}}},
		"ours and an unclear one":                      {checks: []Check{inSuite(green, 5), inSuite(green, 9)}, runs: []WorkflowRun{ours, namesake}, starts: map[int64]startsWith{1: {by: startsByTheOne}, 2: {by: startsUnknown}}},
		"ours and an unreadable one":                   {checks: []Check{inSuite(green, 5), inSuite(green, 9)}, runs: []WorkflowRun{ours, namesake}, starts: map[int64]startsWith{1: {by: startsByTheOne}, 2: {err: errors.New("down")}}},
		"another label's, ours unseen":                 {checks: []Check{inSuite(green, 9)}, runs: []WorkflowRun{namesake}, starts: map[int64]startsWith{2: {by: startsByTheOne}}, label: []int64{1, 2}, want: ActionBlock},
		"another label's, ours skipped and unreadable": {checks: []Check{inSuite(ciCheck("build", "skipped"), 5), inSuite(green, 9)}, runs: []WorkflowRun{ours, namesake}, starts: map[int64]startsWith{1: {err: errors.New("down")}, 2: {by: startsByTheOne}}, label: []int64{1, 2}, want: ActionBlock},
		"another label's, ours not listed":             {checks: []Check{inSuite(green, 5), inSuite(green, 9)}, runs: []WorkflowRun{namesake}, starts: map[int64]startsWith{2: {by: startsByTheOne}}, label: []int64{1, 2}, want: ActionBlock},
		"of no pull request":                           {checks: []Check{inSuite(green, 5)}, runs: []WorkflowRun{nobody}, starts: map[int64]startsWith{1: {by: startsByTheOne}}, want: ActionWait},
		"of two pull requests":                         {checks: []Check{inSuite(green, 8)}, runs: []WorkflowRun{both}, starts: map[int64]startsWith{1: {by: startsByTheOne}}, want: ActionWait},
		"of two, at the last look":                     {checks: []Check{inSuite(green, 8)}, runs: []WorkflowRun{both}, starts: map[int64]startsWith{1: {by: startsByTheOne}}, last: true, want: ActionBlock},
		"of two, and ours":                             {checks: []Check{inSuite(green, 8), inSuite(green, 5)}, runs: []WorkflowRun{both, ours}, starts: map[int64]startsWith{1: {by: startsByTheOne}}},
		"of two, no label starts it":                   {checks: []Check{inSuite(green, 8)}, runs: []WorkflowRun{both}, starts: map[int64]startsWith{1: {by: startsByOther}}, want: ActionStartCI},
		"one of another app":                           {checks: []Check{{Name: "build", Status: "completed", Conclusion: "success", AppID: otherApp}}},
		"of another pull request":                      {checks: []Check{inSuite(green, 6)}, runs: []WorkflowRun{elsewhere}, starts: map[int64]startsWith{1: {by: startsByTheOne}}, want: ActionStartCI},
		"a workflow no label starts":                   {checks: []Check{inSuite(green, 9)}, runs: []WorkflowRun{namesake}, starts: map[int64]startsWith{2: {by: startsByOther}}, want: ActionStartCI},
		"only an unclear one":                          {checks: []Check{inSuite(green, 9)}, runs: []WorkflowRun{namesake}, starts: map[int64]startsWith{2: {by: startsUnknown}}, want: ActionBlock},
		"a running one is not counted":                 {checks: []Check{inSuite(Check{Name: "build", Status: "in_progress", AppID: GitHubActionsAppID}, 5)}, runs: []WorkflowRun{ours}, starts: map[int64]startsWith{1: {by: startsByTheOne}}, want: ActionStartCI},
	} {
		t.Run(name, func(t *testing.T) {
			f, pr := okFacts(), okPR()
			pr.CI = byLabel
			f.CIApps = []int64{GitHubActionsAppID, otherApp}
			f.LastTry = tc.last
			f.runs = headRuns{pr: 7, all: tc.runs, starts: tc.starts, label: []string{workflowPath(1)}}
			for _, id := range tc.label[min(1, len(tc.label)):] {
				f.runs.label = append(f.runs.label, workflowPath(id))
			}
			d, done := f.labelCheck(&pr, tc.checks)
			if tc.want == "" {
				assert.False(t, done, d.Reason)
				return
			}
			assert.True(t, done)
			assert.Equal(t, tc.want, d.Action, d.Reason)
		})
	}
}
