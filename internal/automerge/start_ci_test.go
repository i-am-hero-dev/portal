package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

var byLabel = prpolicy.CI{Label: "ci", Check: "build"}

func ciCheck(name, conclusion string) Check {
	return Check{Name: name, Status: "completed", Conclusion: conclusion, AppID: GitHubActionsAppID}
}

// labelRun is a check of the run that the label started (suite 5, workflow 1 = ci.yml).
func labelRun(c Check) Check {
	c.Suite = 5
	return c
}

// labelWorld is a pull request with an ok in a repo whose checks start by a label. The
// check that runs on every push is green.
func labelWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.rules.CI = byLabel
	w.gh.repo.checks = []Check{ciCheck("verify-commits", "success")}
	return w
}

// push makes sha the head on GitHub and in the record.
func (w *world) push(sha string) {
	w.gh.repo.pr.HeadSHA, w.recs.rec.Branches[0].LastSHA, w.in.SHA = sha, sha, sha
}

func (w *world) drop(t *testing.T) {
	t.Helper()
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, w.act.DropCILabel(ctx, w.tasks.task.ID, "alice/portal", 7))
}

func TestStartCI_OnlyAfterTheOK(t *testing.T) {
	for name, hold := range map[string]reaction.Hold{"no ok yet": {Why: "not reviewed"}, "a back": {Why: "said back", Settled: true}} {
		t.Run(name, func(t *testing.T) {
			w := labelWorld(t)
			w.act.Reviews = &fakeReviews{hold}
			if hold.Settled {
				w.reserves("+a", "+b", "-a") // each head is told once
			}
			for _, sha := range []string{sha1, sha2, sha1} {
				w.push(sha)
				w.run(t)
			}
			assert.Empty(t, w.gh.repo.labelled)
			assert.Empty(t, w.gh.repo.merges)
		})
	}
}

func TestStartCI_OnceAtTheHead(t *testing.T) {
	w := labelWorld(t)
	assert.Equal(t, Result{Action: ActionWait, Reason: ciPutWait}, w.run(t))
	for range 2 {
		assert.Equal(t, Result{Action: ActionWait, Reason: ciStartWait}, w.run(t))
	}
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	assert.Empty(t, w.tasks.comments)

	w.gh.repo.checks = append(w.gh.repo.checks, labelRun(Check{Name: "build", Status: "queued", AppID: GitHubActionsAppID}))
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, w.gh.repo.merges)
	w.gh.repo.checks[1] = labelRun(ciCheck("build", "success"))
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges)
	assert.Len(t, w.gh.repo.labelled, 1)
}

func TestStartCI_ARedRunIsABack(t *testing.T) {
	w := labelWorld(t)
	w.run(t)
	w.gh.repo.checks = append(w.gh.repo.checks, ciCheck("build", "failure"))
	assert.Equal(t, ActionFail, w.run(t).Action)
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
	assert.Len(t, w.gh.repo.labelled, 1)
}

func TestStartCI_OtherChecksAreNotEnough(t *testing.T) {
	forged := ciCheck("build", "success")
	forged.AppID = 999
	for name, checks := range map[string][]Check{
		"none": nil, "another one": {ciCheck("verify-commits", "success")}, "a run of a foreign app": {forged},
	} {
		w := labelWorld(t)
		w.gh.repo.checks = checks
		assert.Equal(t, ActionWait, w.run(t).Action, name)
		assert.Empty(t, w.gh.repo.merges, name)
		assert.Len(t, w.gh.repo.labelled, 1, name)
	}
}

func TestStartCI_WaitsForWhatIsKnownWithoutIt(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*fakeRepo)
		action Action
	}{
		"a conflict":           {func(r *fakeRepo) { r.pr.MergeableState = "dirty" }, ActionFail},
		"not known yet":        {func(r *fakeRepo) { r.pr.MergeableState = "unknown" }, ActionWait},
		"a draft":              {func(r *fakeRepo) { r.pr.Draft = true }, ActionBlock},
		"another check is red": {func(r *fakeRepo) { r.checks[0].Conclusion = "failure" }, ActionFail},
	} {
		w := labelWorld(t)
		tc.change(w.gh.repo)
		assert.Equal(t, tc.action, w.run(t).Action, name)
		assert.Empty(t, w.gh.repo.labelled, name)
	}
	w := labelWorld(t)
	w.gh.repo.pr.MergeableState = "blocked" // GitHub wants the check that the label starts
	w.run(t)
	assert.Len(t, w.gh.repo.labelled, 1)
}

func TestStartCI_ALabelOfAnOlderHead(t *testing.T) {
	w := labelWorld(t)
	w.run(t)
	w.push(sha2) // the label was not taken off
	w.run(t)
	assert.Equal(t, []string{sha1, sha2}, w.gh.repo.labelled)

	w = labelWorld(t)
	w.gh.repo.pr.Labels = []string{"ci"} // a record from before, or put on by hand
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}

func TestStartCI_LostAnswer(t *testing.T) {
	w := labelWorld(t)
	w.gh.repo.labelFail = errors.New("no answer")
	assert.Equal(t, labelWait, w.run(t).Reason)
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}

func TestStartCI_StoppedBeforeTheLabel(t *testing.T) {
	w := labelWorld(t)
	w.gh.repo.labelDown = errors.New("502")
	assert.Equal(t, labelWait, w.run(t).Reason)
	require.NotNil(t, w.recs.rec.CIAskOf("alice/portal", 7))
	assert.Empty(t, w.gh.repo.labelled)
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
}

func TestStartCI_BackToAnEarlierHead(t *testing.T) {
	w := labelWorld(t)
	now := w.clock()
	w.run(t)
	w.push(sha2)
	w.drop(t)
	w.push(sha1)
	w.run(t)
	assert.Len(t, w.gh.repo.labelled, 1, "the run of its first label may still show up")
	*now = now.Add(model.CIStartGrace)
	w.run(t)
	assert.Equal(t, []string{sha1, sha1}, w.gh.repo.labelled)
}

func TestDropCILabel_AfterAPush(t *testing.T) {
	w := labelWorld(t)
	w.run(t)
	require.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels)
	w.act.Reviews = &fakeReviews{reaction.Hold{Why: "not reviewed"}}
	w.gh.repo.pr.Labels = append(w.gh.repo.pr.Labels, "bug")
	w.push(sha2)
	w.drop(t)
	assert.Equal(t, []string{"bug"}, w.gh.repo.pr.Labels)
	w.run(t)
	assert.Len(t, w.gh.repo.labelled, 1, "the new commit has no ok")
}

func TestDropCILabel_ALateEvent(t *testing.T) {
	w := labelWorld(t)
	w.push(sha2)
	w.run(t)
	w.drop(t)
	assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels, "it was put on for this very head")
}

func TestDropCILabel_NotOurs(t *testing.T) {
	for name, change := range map[string]func(*world){
		"auto-merge is off":          func(w *world) { w.act.Settings = fakeSettings{} },
		"the repo starts by itself":  func(w *world) { w.gh.repo.rules.CI = prpolicy.CI{} },
		"the pull request is closed": func(w *world) { w.gh.repo.pr.Open = false },
	} {
		w := labelWorld(t)
		w.gh.repo.pr.Labels = []string{"ci"}
		change(w)
		w.drop(t)
		assert.Equal(t, []string{"ci"}, w.gh.repo.pr.Labels, name)
	}
}

func TestEvaluateRemote_ASkippedRunOfAnotherLabel(t *testing.T) {
	f, pr := okFacts(), okPR()
	pr.CI = byLabel
	f.runs = headRuns{pr: 7, all: []WorkflowRun{{ID: 5, Suite: 5, Workflow: 1, Event: eventPullRequest, PullRequests: []PRNumber{{Number: 7}}}}, starts: map[int64]startsWith{1: {by: startsByTheOne}}}
	skipped := labelRun(ciCheck("build", "skipped"))
	judge := func(checks ...Check) Decision { return EvaluateRemote(&f, &pr, checks, len(checks)) }
	assert.Equal(t, ActionStartCI, judge(skipped).Action, "no run of it yet")
	assert.Equal(t, ActionWait, judge(labelRun(Check{Name: "build", Status: "in_progress", AppID: GitHubActionsAppID}), skipped).Action)
	assert.Equal(t, ActionMerge, judge(labelRun(ciCheck("build", "success")), skipped).Action)
	assert.Equal(t, ActionBlock, judge(labelRun(ciCheck("build", "success")), ciCheck("lint", "skipped")).Action, "only the check of the label")
	pr.CI = prpolicy.CI{}
	assert.Equal(t, ActionBlock, judge(ciCheck("build", "success"), skipped).Action)
}

// The workflow looks again by itself until the task is told that no run came.
func TestStartCI_NoRunComes(t *testing.T) {
	w := labelWorld(t)
	env := temporaltest.NewEnv()
	env.SetTestTimeout(time.Minute)
	w.act.Now = env.Now
	env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(w.act.Run, activityOptions())
	env.ExecuteWorkflow(WorkflowName, w.in)
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "its check build has not started")

	w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "success")))
	assert.Equal(t, ActionMerge, w.run(t).Action, "a late run still merges")
}
